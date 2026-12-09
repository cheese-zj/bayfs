package auth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/cheese-zj/agentdrive/internal/config"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

// LoadOAuthConfig builds an *oauth2.Config from an imported Google Desktop App client file.
func LoadOAuthConfig(clientFile string, scopes []string) (*oauth2.Config, error) {
	raw, err := os.ReadFile(clientFile)
	if err != nil {
		return nil, fmt.Errorf("read OAuth client %s: %w", clientFile, err)
	}
	if _, err := ParseDesktopClientJSON(raw); err != nil {
		return nil, err
	}
	oauthCfg, err := google.ConfigFromJSON(raw, scopes...)
	if err != nil {
		return nil, fmt.Errorf("build OAuth config: %w", err)
	}
	return oauthCfg, nil
}

// SaveToken atomically persists an OAuth2 token with 0600 permissions.
func SaveToken(path string, tok *oauth2.Token) error {
	data, err := json.MarshalIndent(tok, "", "  ")
	if err != nil {
		return fmt.Errorf("encode token: %w", err)
	}
	data = append(data, '\n')
	f, err := os.CreateTemp(filepath.Dir(path), ".token-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp token: %w", err)
	}
	tmp := f.Name()
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return fmt.Errorf("chmod temp token: %w", err)
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return fmt.Errorf("write temp token: %w", err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("close temp token: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("replace token: %w", err)
	}
	return nil
}

// LoadToken reads a persisted OAuth2 token from disk.
func LoadToken(path string) (*oauth2.Token, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read token %s: %w", path, err)
	}
	var tok oauth2.Token
	if err := json.Unmarshal(raw, &tok); err != nil {
		return nil, fmt.Errorf("parse token %s: %w", path, err)
	}
	return &tok, nil
}

// persistingTokenSource wraps an oauth2.TokenSource and writes refreshed tokens back to disk.
type persistingTokenSource struct {
	mu      sync.Mutex
	path    string
	current *oauth2.Token
	base    oauth2.TokenSource
}

// NewPersistingTokenSource returns a TokenSource that saves refreshed tokens to tokenPath.
// Uses context.WithoutCancel(ctx) so caller signal/request cancellations do not break
// background or shutdown token refreshes.
func NewPersistingTokenSource(ctx context.Context, oauthCfg *oauth2.Config, initial *oauth2.Token, tokenPath string) oauth2.TokenSource {
	return &persistingTokenSource{
		path:    tokenPath,
		current: initial,
		base:    oauthCfg.TokenSource(context.WithoutCancel(ctx), initial),
	}
}

func (p *persistingTokenSource) Token() (*oauth2.Token, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	tok, err := p.base.Token()
	if err != nil {
		return nil, err
	}
	if p.current == nil || tok.AccessToken != p.current.AccessToken || tok.RefreshToken != p.current.RefreshToken {
		// Preserve existing refresh token if Google omitted it during refresh.
		if tok.RefreshToken == "" && p.current != nil {
			tok.RefreshToken = p.current.RefreshToken
		}
		_ = SaveToken(p.path, tok)
		p.current = tok
	}
	return tok, nil
}

// LoginWithBrowser executes a PKCE OAuth2 loopback flow in the user's browser.
func LoginWithBrowser(ctx context.Context, oauthCfg *oauth2.Config, out io.Writer, noBrowser bool) (*oauth2.Token, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("listen on localhost for OAuth callback: %w", err)
	}
	defer listener.Close()

	addr := listener.Addr().(*net.TCPAddr)
	redirectURL := fmt.Sprintf("http://127.0.0.1:%d/callback", addr.Port)

	cfgCopy := *oauthCfg
	cfgCopy.RedirectURL = redirectURL

	state, err := randomURLToken(24)
	if err != nil {
		return nil, err
	}
	verifier := oauth2.GenerateVerifier()

	authURL := cfgCopy.AuthCodeURL(
		state,
		oauth2.AccessTypeOffline,
		oauth2.SetAuthURLParam("prompt", "consent"),
		oauth2.S256ChallengeOption(verifier),
	)

	type callbackResult struct {
		code string
		err  error
	}
	resultCh := make(chan callbackResult, 1)

	mux := http.NewServeMux()
	mux.HandleFunc("/callback", func(w http.ResponseWriter, r *http.Request) {
		if errParam := r.URL.Query().Get("error"); errParam != "" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, callbackErrorHTML(errParam))
			select {
			case resultCh <- callbackResult{err: fmt.Errorf("google oauth error: %s", errParam)}:
			default:
			}
			return
		}
		if r.URL.Query().Get("state") != state {
			http.Error(w, "Invalid OAuth state parameter.", http.StatusBadRequest)
			select {
			case resultCh <- callbackResult{err: errors.New("OAuth state mismatch")}:
			default:
			}
			return
		}
		code := r.URL.Query().Get("code")
		if code == "" {
			http.Error(w, "Missing authorization code.", http.StatusBadRequest)
			select {
			case resultCh <- callbackResult{err: errors.New("missing OAuth authorization code")}:
			default:
			}
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, callbackSuccessHTML)
		select {
		case resultCh <- callbackResult{code: code}:
		default:
		}
	})

	srv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		_ = srv.Serve(listener)
	}()
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()

	fmt.Fprintln(out, "")
	browserOpened := false
	if !noBrowser && CanOpenBrowser() {
		if err := OpenBrowser(authURL); err == nil {
			browserOpened = true
		}
	}
	if browserOpened {
		fmt.Fprintln(out, "Opening Google sign-in in your browser...")
		fmt.Fprintf(out, "If the browser does not open, visit:\n  %s\n\n", authURL)
	} else {
		fmt.Fprintln(out, "Open this URL in your browser to sign in:")
		fmt.Fprintf(out, "  %s\n\n", authURL)
		if runtime.GOOS != "darwin" && runtime.GOOS != "windows" && !CanOpenBrowser() {
			fmt.Fprintf(out, "Headless/SSH note: forward the loopback callback port from your local machine:\n  ssh -L %d:127.0.0.1:%d <user>@<host>\n\n", addr.Port, addr.Port)
		}
	}
	fmt.Fprintln(out, "Note: Google will show 'This app isn't verified' because it is your own private Cloud project.")
	fmt.Fprintln(out, "      Click  Advanced -> Go to <your app> (unsafe)  to continue.")
	fmt.Fprintln(out, "")

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case res := <-resultCh:
		if res.err != nil {
			return nil, res.err
		}
		tok, err := cfgCopy.Exchange(ctx, res.code, oauth2.VerifierOption(verifier))
		if err != nil {
			return nil, fmt.Errorf("exchange OAuth code for token: %w", err)
		}
		return tok, nil
	}
}

// TokenSourceForAccount loads client JSON and token JSON and returns an auto-persisting TokenSource.
func TokenSourceForAccount(ctx context.Context, paths config.Paths, cfg *config.Config, acct config.Account) (oauth2.TokenSource, error) {
	cl, err := cfg.ResolveClient(acct.ClientName)
	if err != nil {
		return nil, err
	}
	scopes, err := config.OAuthScopesForMode(acct.Mode)
	if err != nil {
		return nil, err
	}
	oauthCfg, err := LoadOAuthConfig(cl.FilePath, scopes)
	if err != nil {
		return nil, err
	}
	tokPath := paths.TokenFile(acct.Name)
	tok, err := LoadToken(tokPath)
	if err != nil {
		return nil, fmt.Errorf("account %q is not logged in (missing token); run `agentdrive auth login %s`: %w", acct.Name, acct.Name, err)
	}
	return NewPersistingTokenSource(ctx, oauthCfg, tok, tokPath), nil
}

// CanOpenBrowser reports whether a local desktop browser opener is available.
func CanOpenBrowser() bool {
	switch runtime.GOOS {
	case "darwin", "windows":
		return true
	default:
		return canOpenUnixBrowser(os.Getenv, exec.LookPath)
	}
}

func canOpenUnixBrowser(getenv func(string) string, lookPath func(string) (string, error)) bool {
	if getenv("DISPLAY") == "" && getenv("WAYLAND_DISPLAY") == "" {
		return false
	}
	_, err := lookPath("xdg-open")
	return err == nil
}

// OpenBrowser opens url in the user's default system browser.
func OpenBrowser(url string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
			return errors.New("no graphical display detected (DISPLAY and WAYLAND_DISPLAY are unset)")
		}
		xdg, err := exec.LookPath("xdg-open")
		if err != nil {
			return errors.New("xdg-open not found in PATH")
		}
		cmd = exec.Command(xdg, url)
	}
	return cmd.Start()
}

func randomURLToken(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

const callbackSuccessHTML = `<!doctype html>
<html>
<head><meta charset="utf-8"><title>agentdrive — Authenticated</title>
<style>body{font-family:-apple-system,BlinkMacSystemFont,sans-serif;max-width:520px;margin:80px auto;padding:0 24px;color:#111;line-height:1.5}
.card{border:1px solid #e5e7eb;border-radius:12px;padding:24px;box-shadow:0 4px 16px rgba(0,0,0,.04)}
h1{font-size:20px;margin:0 0 8px}p{color:#4b5563;margin:0}</style></head>
<body><div class="card"><h1>agentdrive is connected</h1>
<p>Authentication succeeded. You can close this tab and return to your terminal.</p></div></body></html>`

func callbackErrorHTML(code string) string {
	return fmt.Sprintf(`<!doctype html><html><body style="font-family:sans-serif;max-width:520px;margin:80px auto">
<h1>Authentication cancelled</h1><p>Google returned: <code>%s</code>. You can close this tab.</p></body></html>`, html.EscapeString(code))
}
