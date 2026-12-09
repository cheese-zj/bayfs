package fileprovider

import _ "embed"

// Embedded macOS File Provider sources so `agentdrive mount --native` can build and
// install ~/Applications/AgentDrive.app from any working directory on macOS.

//go:embed HostApp.swift
var HostAppSwift string

//go:embed Extension.swift
var ExtensionSwift string

//go:embed App-Info.plist
var AppInfoPlist string

//go:embed Ext-Info.plist
var ExtInfoPlist string

//go:embed Entitlements.plist
var EntitlementsPlist string
