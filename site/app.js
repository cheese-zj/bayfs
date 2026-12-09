(() => {
  "use strict";

  const announcer = document.getElementById("live-announcer");

  function announce(message) {
    if (!announcer) return;
    announcer.textContent = "";
    window.requestAnimationFrame(() => {
      announcer.textContent = message;
    });
  }

  /* ------------------------------------------------------------------------
     1. Monochrome White Light-Wave Canvas Shader (Hero Backdrop)
     Inspired by Vercel Labs TUI monochrome interference shaders.
     ------------------------------------------------------------------------ */
  function initHeroWave() {
    const canvas = document.getElementById("hero-wave");
    if (!canvas) return;
    const ctx = canvas.getContext("2d", { alpha: true });
    if (!ctx) return;

    const reducedMotionQuery = window.matchMedia("(prefers-reduced-motion: reduce)");
    let reduceMotion = reducedMotionQuery.matches;
    let rafId = null;
    let isVisible = true;
    let width = 0;
    let height = 0;
    let dpr = 1;
    let startTime = performance.now();

    function resize() {
      const rect = canvas.getBoundingClientRect();
      width = Math.max(320, Math.floor(rect.width));
      height = Math.max(240, Math.floor(rect.height));
      dpr = Math.min(window.devicePixelRatio || 1, 2);
      canvas.width = Math.floor(width * dpr);
      canvas.height = Math.floor(height * dpr);
      ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
    }

    function drawFrame(elapsedSeconds) {
      ctx.clearRect(0, 0, width, height);

      const lineCount = 24;
      const xStep = width < 640 ? 12 : 10;
      const baseTop = height * 0.1;
      const span = height * 0.78;
      const t = elapsedSeconds * 0.52;

      for (let i = 0; i < lineCount; i++) {
        const norm = i / (lineCount - 1);
        const envelope = Math.sin(norm * Math.PI);
        const yBase = baseTop + norm * span;
        const phase = i * 0.34;
        const alpha = 0.024 + envelope * 0.115;

        ctx.beginPath();
        for (let x = 0; x <= width + xStep; x += xStep) {
          const u = x / width;
          // Interference field: three superposed monochrome harmonics
          const wave1 = Math.sin(u * 5.2 + t + phase) * (16 + envelope * 22);
          const wave2 = Math.cos(u * 9.6 - t * 0.72 + phase * 1.35) * (7 + envelope * 11);
          const wave3 = Math.sin((u * 3.1 + norm * 2.4) * Math.PI - t * 0.45) * 9;
          const xBias = 0.38 + 0.62 * Math.sin(u * Math.PI * 0.92 + 0.2);
          const y = yBase + (wave1 + wave2 + wave3) * xBias;

          if (x === 0) {
            ctx.moveTo(x, y);
          } else {
            ctx.lineTo(x, y);
          }
        }

        ctx.strokeStyle = `rgba(255, 255, 255, ${alpha.toFixed(4)})`;
        ctx.lineWidth = i % 6 === 0 ? 1.15 : 0.75;
        ctx.stroke();
      }

      // Fine horizontal scan hairlines for subtle terminal cadence
      ctx.fillStyle = "rgba(255, 255, 255, 0.018)";
      for (let y = 24; y < height; y += 36) {
        ctx.fillRect(0, y, width, 1);
      }
    }

    function stopLoop() {
      if (rafId !== null) {
        window.cancelAnimationFrame(rafId);
        rafId = null;
      }
    }

    let lastRender = 0;
    function tick(now) {
      if (!isVisible || document.hidden || reduceMotion) {
        rafId = null;
        return;
      }
      // Cap at ~30fps for calm motion and minimal CPU overhead
      if (now - lastRender >= 32) {
        lastRender = now;
        drawFrame((now - startTime) / 1000);
      }
      rafId = window.requestAnimationFrame(tick);
    }

    function startLoop() {
      if (reduceMotion) {
        stopLoop();
        drawFrame(1.4);
        return;
      }
      if (rafId === null && isVisible && !document.hidden) {
        rafId = window.requestAnimationFrame(tick);
      }
    }

    resize();
    startLoop();

    let resizeTimer = null;
    window.addEventListener("resize", () => {
      window.clearTimeout(resizeTimer);
      resizeTimer = window.setTimeout(() => {
        resize();
        if (reduceMotion) {
          drawFrame(1.4);
        }
      }, 120);
    });

    if ("IntersectionObserver" in window) {
      const observer = new IntersectionObserver(
        (entries) => {
          isVisible = entries.some((entry) => entry.isIntersecting);
          if (isVisible) {
            startLoop();
          } else {
            stopLoop();
          }
        },
        { threshold: 0.02 }
      );
      observer.observe(canvas);
    }

    document.addEventListener("visibilitychange", () => {
      if (document.hidden) {
        stopLoop();
      } else {
        startLoop();
      }
    });

    reducedMotionQuery.addEventListener("change", (event) => {
      reduceMotion = event.matches;
      startLoop();
    });
  }

  /* ------------------------------------------------------------------------
     2. Shared Keyboard-Accessible Tab Helper
     ------------------------------------------------------------------------ */
  function bindTabKeyboard(tabs, activateFn) {
    tabs.forEach((tab, idx) => {
      tab.addEventListener("keydown", (event) => {
        let nextIndex = null;
        if (event.key === "ArrowRight") {
          nextIndex = (idx + 1) % tabs.length;
        } else if (event.key === "ArrowLeft") {
          nextIndex = (idx - 1 + tabs.length) % tabs.length;
        } else if (event.key === "Home") {
          nextIndex = 0;
        } else if (event.key === "End") {
          nextIndex = tabs.length - 1;
        }
        if (nextIndex !== null) {
          event.preventDefault();
          activateFn(tabs[nextIndex]);
          tabs[nextIndex].focus();
        }
      });
    });
  }

  /* ------------------------------------------------------------------------
     3. Hero Terminal Showcase Tabs & Graceful Media Fallback
     ------------------------------------------------------------------------ */
  function initShowcaseTabs() {
    const tabs = Array.from(document.querySelectorAll(".showcase-tab"));
    const panels = Array.from(document.querySelectorAll(".showcase-panel"));
    const titleEl = document.getElementById("showcase-title");
    const videoEl = document.getElementById("showcase-video");

    if (!tabs.length) return;

    function activateTab(selectedTab) {
      const key = selectedTab.dataset.showcase;
      const targetId = `panel-${key}`;

      tabs.forEach((tab) => {
        const active = tab === selectedTab;
        tab.classList.toggle("is-active", active);
        tab.setAttribute("aria-selected", String(active));
        tab.tabIndex = active ? 0 : -1;
      });

      panels.forEach((panel) => {
        const active = panel.id === targetId;
        panel.classList.toggle("is-active", active);
        panel.hidden = !active;
      });

      if (titleEl && selectedTab.dataset.title) {
        titleEl.textContent = selectedTab.dataset.title;
      }

      if (videoEl && key !== "reel" && !videoEl.paused) {
        videoEl.pause();
      }
    }

    tabs.forEach((tab) => {
      tab.addEventListener("click", () => activateTab(tab));
    });
    bindTabKeyboard(tabs, activateTab);

    // Graceful fallback if screenshot or video assets are not rendered yet
    const mediaImages = document.querySelectorAll(".media-frame img");
    mediaImages.forEach((img) => {
      const markBroken = () => {
        const frame = img.closest(".media-frame");
        if (!frame) return;
        frame.classList.add("is-broken");
        const fallback = frame.querySelector(".media-fallback");
        if (fallback) fallback.hidden = false;
      };
      img.addEventListener("error", markBroken);
      if (img.complete && img.naturalWidth === 0) {
        markBroken();
      }
    });

    if (videoEl) {
      const sourceEl = videoEl.querySelector("source");
      const markVideoBroken = () => {
        const frame = videoEl.closest(".media-frame");
        if (!frame) return;
        frame.classList.add("is-broken");
        const fallback = frame.querySelector(".media-fallback");
        if (fallback) fallback.hidden = false;
      };
      videoEl.addEventListener("error", markVideoBroken);
      if (sourceEl) {
        sourceEl.addEventListener("error", markVideoBroken);
      }
    }
  }

  /* ------------------------------------------------------------------------
     4. MCP & Quickstart Config Switcher
     ------------------------------------------------------------------------ */
  function initConfigSwitcher() {
    const tabs = Array.from(document.querySelectorAll(".config-tab"));
    const panels = Array.from(document.querySelectorAll(".config-panel"));
    const copyBtn = document.getElementById("config-copy-btn");
    const demoJumpBtn = document.getElementById("jump-offline-demo");

    if (!tabs.length) return;

    function activateConfig(selectedTab) {
      const key = selectedTab.dataset.config;
      const targetPanelId = `cfg-panel-${key}`;

      tabs.forEach((tab) => {
        const active = tab === selectedTab;
        tab.classList.toggle("is-active", active);
        tab.setAttribute("aria-selected", String(active));
        tab.tabIndex = active ? 0 : -1;
      });

      panels.forEach((panel) => {
        const active = panel.id === targetPanelId;
        panel.classList.toggle("is-active", active);
        panel.hidden = !active;
      });

      if (copyBtn) {
        copyBtn.dataset.copyTarget = `code-${key}`;
      }
    }

    tabs.forEach((tab) => {
      tab.addEventListener("click", () => activateConfig(tab));
    });
    bindTabKeyboard(tabs, activateConfig);

    if (demoJumpBtn) {
      demoJumpBtn.addEventListener("click", () => {
        const demoTab = document.getElementById("cfg-tab-demo");
        const installSection = document.getElementById("install");
        if (demoTab) {
          activateConfig(demoTab);
        }
        if (installSection) {
          installSection.scrollIntoView({ behavior: "smooth", block: "start" });
        }
      });
    }
  }

  /* ------------------------------------------------------------------------
     5. Copy-to-Clipboard Controls
     ------------------------------------------------------------------------ */
  async function writeClipboard(text) {
    if (navigator.clipboard && window.isSecureContext) {
      await navigator.clipboard.writeText(text);
      return;
    }
    const helper = document.createElement("textarea");
    helper.value = text;
    helper.setAttribute("readonly", "");
    helper.style.position = "fixed";
    helper.style.opacity = "0";
    document.body.appendChild(helper);
    helper.select();
    document.execCommand("copy");
    document.body.removeChild(helper);
  }

  function initCopyButtons() {
    const buttons = document.querySelectorAll(".copy-btn");
    buttons.forEach((btn) => {
      let resetTimer = null;
      btn.addEventListener("click", async () => {
        const targetId = btn.dataset.copyTarget;
        const targetEl = targetId ? document.getElementById(targetId) : null;
        if (!targetEl) return;

        const text = targetEl.textContent.trim();
        const labelEl = btn.querySelector(".copy-label");
        const originalText = labelEl ? labelEl.dataset.orig || labelEl.textContent : "Copy";
        if (labelEl && !labelEl.dataset.orig) {
          labelEl.dataset.orig = originalText;
        }

        try {
          await writeClipboard(text);
          btn.classList.add("is-copied");
          if (labelEl) labelEl.textContent = "Copied";
          announce("Copied snippet to clipboard.");
        } catch (_err) {
          if (labelEl) labelEl.textContent = "Copy failed";
          announce("Unable to access clipboard.");
        }

        window.clearTimeout(resetTimer);
        resetTimer = window.setTimeout(() => {
          btn.classList.remove("is-copied");
          if (labelEl) labelEl.textContent = originalText;
        }, 1800);
      });
    });
  }

  /* ------------------------------------------------------------------------
     6. 18 MCP Tools Category Filter
     ------------------------------------------------------------------------ */
  function initToolFilter() {
    const pills = Array.from(document.querySelectorAll(".filter-pill"));
    const cards = Array.from(document.querySelectorAll("#tool-grid .tool-card"));
    if (!pills.length || !cards.length) return;

    function applyFilter(category) {
      let shown = 0;
      cards.forEach((card) => {
        const matches = category === "all" || card.dataset.category === category;
        card.hidden = !matches;
        if (matches) shown += 1;
      });
      pills.forEach((pill) => {
        const active = pill.dataset.filter === category;
        pill.classList.toggle("is-active", active);
        pill.setAttribute("aria-pressed", String(active));
      });
      announce(`Showing ${shown} MCP tools.`);
    }

    pills.forEach((pill) => {
      pill.addEventListener("click", () => {
        applyFilter(pill.dataset.filter || "all");
      });
    });
  }

  initHeroWave();
  initShowcaseTabs();
  initConfigSwitcher();
  initCopyButtons();
  initToolFilter();
})();
