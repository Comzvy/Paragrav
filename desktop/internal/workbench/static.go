package workbench

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"paragrav-desktop/assets"
)

const (
	cacheControlImmutable   = "public, max-age=31536000, immutable"
	cacheControlNoStore     = "no-cache, no-store, must-revalidate"
	mainJSTransformRevision = "win-desktop-v9"
)

var (
	mainJSTouchGateOld       = []byte(`(!!window.Android||navigator.maxTouchPoints>0)`)
	mainJSTouchGateNew       = []byte(`(!window.__AG_DESKTOP_PLATFORM__&&(!!window.Android||navigator.maxTouchPoints>0))`)
	mainJSAndroidAppOld      = []byte(`Paragrav Android desktop app.`)
	mainJSAndroidAppNew      = []byte(`Paragrav Windows desktop app.`)
	mainJSAGAndroidOld       = []byte(`Antigravity Android desktop app.`)
	mainJSAGAndroidNew       = []byte(`Paragrav Windows desktop app.`)
	mainJSSidecarOld         = []byte(`let ja=document.createElement("iframe");try{Gva(ja,2,Y)}catch`)
	mainJSSidecarNew         = []byte(`let ja=document.createElement("iframe");try{Gva(ja,2,window.__agRewriteSidecarUrl?window.__agRewriteSidecarUrl(Y):Y)}catch`)
	mainJSOpenNewTabOld      = []byte(`ua=m?{id:"open-in-new-tab",label:ua,icon:x3("open_in_new"),testId:"conversation-open-in-new-tab-menu-item",onClick:m}:void 0;`)
	mainJSOpenNewTabNew      = []byte(`ua=void 0;`)
	mainJSAddFolderOld       = []byte(`let h=d.showInteractiveFolderPicker,k=d.recordError,/*__agDefaultProjectDirPatch*/l="/storage/emulated/0";`)
	mainJSAddFolderNew       = []byte(`let h=async _o=>{if(typeof window!=="undefined"&&typeof window.__agPickNativeFolder==="function"){return await window.__agPickNativeFolder();}return await d.showInteractiveFolderPicker(_o);},k=d.recordError,l=((typeof window!=="undefined"&&window.__APP_CONFIG__&&(window.__APP_CONFIG__.userHome||window.__APP_CONFIG__.workspaceRoot||window.__APP_CONFIG__.home))||"C:\\");`)
	mainJSEmulatedSlashDQ    = []byte(`"/storage/emulated/0/"`)
	mainJSEmulatedDQ         = []byte(`"/storage/emulated/0"`)
	mainJSEmulatedSlashSQ    = []byte(`'/storage/emulated/0/'`)
	mainJSEmulatedSQ         = []byte(`'/storage/emulated/0'`)
	mainJSWinDefaultDirExpr  = []byte(`((typeof window!=="undefined"&&window.__APP_CONFIG__&&(window.__APP_CONFIG__.userHome||window.__APP_CONFIG__.workspaceRoot||window.__APP_CONFIG__.home))||"C:\\")`)

	// Native Antigravity Desktop Remote Control unlocks (Workstream D #100):
	// WebView2 runs as host ej.Web.Desktop instead of ej.Electron, which hid
	// upstream's native Remote Control toggle, device nickname, and official
	// https://antigravity.google/remote/r/<instanceId> QR code (psd/osd in Wsd).
	mainJSRemoteFlagCheckOld  = []byte(`b==="enable-audio-transcription"||b==="enable-remote-ai"||b==="enable-github-decorator"||b==="enable-voice-relay"||b==="enable-i18n"`)
	mainJSRemoteFlagCheckNew  = []byte(`b==="enable-audio-transcription"||b==="enable-remote-ai"||b==="enable-github-decorator"||b==="enable-voice-relay"||b==="enable-i18n"||b==="remote-control-setting-enabled"`)
	mainJSRemoteFlagListOld   = []byte(`["enable-audio-transcription","enable-remote-ai","enable-github-decorator","enable-voice-relay","enable-i18n"]`)
	mainJSRemoteFlagListNew   = []byte(`["enable-audio-transcription","enable-remote-ai","enable-github-decorator","enable-voice-relay","enable-i18n","remote-control-setting-enabled"]`)
	mainJSRemoteFeatureOld    = []byte("remoteControl:{feature:{available:!1,sessionVisibilityEnabled:!1},applyAll:[{runtimeGating:{customFlag:\"remote-control-setting-enabled\",host:[ej.Electron,ej.Web.Desktop.RemoteControl,ej.Web.Mobile.RemoteControl]},feature:{available:!0}},{runtimeGating:{customFlag:\"remote-control-session-visibility\",\nhost:[ej.Electron]},feature:{sessionVisibilityEnabled:!0}},{runtimeGating:{userCohort:[\"enterprise\"],host:[ej.Electron]},feature:{sessionVisibilityEnabled:!0}}]}")
	mainJSRemoteFeatureNew    = []byte("remoteControl:{feature:{available:!1,sessionVisibilityEnabled:!1},applyAll:[{runtimeGating:{customFlag:\"remote-control-setting-enabled\",host:[ej.Electron,ej.Web.Desktop,ej.Web.Desktop.RemoteControl,ej.Web.Mobile.RemoteControl]},feature:{available:!0}},{runtimeGating:{customFlag:\"remote-control-session-visibility\",\nhost:[ej.Electron,ej.Web.Desktop]},feature:{sessionVisibilityEnabled:!0}},{runtimeGating:{userCohort:[\"enterprise\"],host:[ej.Electron,ej.Web.Desktop]},feature:{sessionVisibilityEnabled:!0}}]}")
	mainJSTsdOld              = []byte(`function Tsd(){var a=qk(),b=!!(0,H.useContext)(Iz)?.userCredentials,c=a.settings.isScreenVisible("App");a=!!a.get("commandSetupScript")?.enabled&&a.settings.isVisible(mj.COMMAND_SETUP_SCRIPT);return{hasCredentials:b,isAppScreenVisible:c,hasCommandSetupScript:a,showEnvironmentsScreen:b||c||a}}`)
	mainJSTsdNew              = []byte(`function Tsd(){var a=qk(),b=!!(0,H.useContext)(Iz)?.userCredentials,c=a.settings.isScreenVisible("App"),d=nsd({includeAdminDisabled:!0});a=!!a.get("commandSetupScript")?.enabled&&a.settings.isVisible(mj.COMMAND_SETUP_SCRIPT);return{hasCredentials:b,isAppScreenVisible:c,hasCommandSetupScript:a,showEnvironmentsScreen:b||c||a||d}}`)
	mainJSWsdOld              = []byte(`function Wsd(){var {hasCredentials:a,isAppScreenVisible:b,showEnvironmentsScreen:c}=Tsd(),d=sQ();if(!c)return null;d=chrome.i18n.getMessage("4628739333107730901",[d.surfaceLower]);return H.createElement(Q1,{title:R1("Credentials"),description:d},b&&H.createElement(psd,null),a&&H.createElement(Psd,null),H.createElement(c2,{screen:"Credentials"}),b&&H.createElement(Asd,null))}`)
	mainJSWsdNew              = []byte(`function Wsd(){var {hasCredentials:a,isAppScreenVisible:b,showEnvironmentsScreen:c}=Tsd(),d=sQ(),f=nsd({includeAdminDisabled:!0});if(!c)return null;d=chrome.i18n.getMessage("4628739333107730901",[d.surfaceLower]);return H.createElement(Q1,{title:R1("Credentials"),description:d},(b||f)&&H.createElement(psd,null),a&&H.createElement(Psd,null),H.createElement(c2,{screen:"Credentials"}),b&&H.createElement(Asd,null))}`)
	mainJSRemoteSearchOld     = []byte(`g=c&&a(mj.REMOTE_CONTROL_ENABLED)&&g&&b==="signedIn"`)
	mainJSRemoteSearchNew     = []byte(`g=a(mj.REMOTE_CONTROL_ENABLED)&&g&&b==="signedIn"`)
	mainJSRemotePrefsHookOld  = []byte(`return{getState:()=>k,onDidChange:g.event}};function wgf(a){`)
	mainJSRemotePrefsHookNew  = []byte(`try{if(typeof window!=="undefined"){window.__agNativeRemotePrefs={getEnabled:()=>!!k.getPrefValue(mj.REMOTE_CONTROL_ENABLED),setEnabled:v=>k.setPrefValue(mj.REMOTE_CONTROL_ENABLED,!!v),getHostname:()=>String(k.getPrefValue(mj.REMOTE_CONTROL_HOSTNAME)||""),setHostname:v=>k.setPrefValue(mj.REMOTE_CONTROL_HOSTNAME,String(v||"")),onDidChange:g.event};}}catch(_){}return{getState:()=>k,onDidChange:g.event}};function wgf(a){`)
	mainJSRemoteRpcHookOld    = []byte(`hostPairingEnabled:E.hostPairingEnabled}}finally{B()}}),C;return{handleCascadeUserInteraction:`)
	mainJSRemoteRpcHookNew    = []byte(`hostPairingEnabled:E.hostPairingEnabled}}finally{B()}}),C;try{if(typeof window!=="undefined"){window.__agNativeRemoteRpc={getRemoteControlInfo:A,mintRemoteControlPairingSecret:async z=>n(B=>B.mintRemoteControlPairingSecret(Ec(oga,{}),z?.signal?{timeoutMs:1E4,signal:z.signal}:{timeoutMs:1E4})),unpairRemoteControlDevice:async z=>n(async B=>{var D=e,E=e;try{E(await D(B.unpairRemoteControlDevice(Ec(nga,{clientInstanceId:z}),{timeoutMs:15E3})))}finally{D()}})};}}catch(_){}return{handleCascadeUserInteraction:`)

	// Windows Desktop Agent-Finished background-only gate:
	// Suppress Dnb() "Agent finished" completion notifications whenever the
	// Paragrav window is open and actively in the foreground (even when viewing
	// another conversation, home, or settings), while keeping background
	// notifications reliable and approval prompts gated on unfocused/other-chat state.
	mainJSAgentFinishedGateOld = []byte(`if(l(p,Rn(t)??void 0))continue;f.cascadeDone&&g?.({soundFile:f.cascadeDone});let u=t.annotations?.coordinator?`)
	mainJSAgentFinishedGateNew = []byte(`if((window.__agAgentNotifications?.isHostForeground?window.__agAgentNotifications.isHostForeground():(typeof document!=="undefined"&&document.visibilityState==="visible"&&document.hasFocus()))||l(p,Rn(t)??void 0))continue;f.cascadeDone&&g?.({soundFile:f.cascadeDone});let u=t.annotations?.coordinator?`)

	// Structural regex fallbacks so TransformMainJSForWindowsDesktop continues
	// working across upstream Antigravity minifier renames (v2.43.0+).
	reMainJSRemoteFlagCheck = regexp.MustCompile(`([A-Za-z0-9_$]+)==="enable-audio-transcription"\|\|[A-Za-z0-9_$]+==="enable-remote-ai"\|\|[A-Za-z0-9_$]+==="enable-github-decorator"\|\|[A-Za-z0-9_$]+==="enable-voice-relay"\|\|[A-Za-z0-9_$]+==="enable-i18n"`)
	reMainJSRemoteFeature   = regexp.MustCompile(`remoteControl:\{feature:\{available:!1,sessionVisibilityEnabled:!1\},applyAll:\[\{runtimeGating:\{customFlag:"remote-control-setting-enabled",host:\[ej\.Electron,ej\.Web\.Desktop\.RemoteControl,ej\.Web\.Mobile\.RemoteControl\]\},feature:\{available:!0\}\},\{runtimeGating:\{customFlag:"remote-control-session-visibility",\s*host:\[ej\.Electron\]\},feature:\{sessionVisibilityEnabled:!0\}\},\{runtimeGating:\{userCohort:\["enterprise"\],host:\[ej\.Electron\]\},feature:\{sessionVisibilityEnabled:!0\}\}\]\}`)
	reMainJSSidecar         = regexp.MustCompile(`let ([A-Za-z0-9_$]+)=document\.createElement\("iframe"\);try\{([A-Za-z0-9_$]+)\(([A-Za-z0-9_$]+),2,([A-Za-z0-9_$]+)\)\}catch`)
	reMainJSOpenNewTab      = regexp.MustCompile(`([A-Za-z0-9_$]+)=[A-Za-z0-9_$]+\?\{id:"open-in-new-tab",label:[A-Za-z0-9_$]+,icon:[A-Za-z0-9_$]+\("open_in_new"\),testId:"conversation-open-in-new-tab-menu-item",onClick:[A-Za-z0-9_$]+\}:void 0;`)
	reMainJSIncludeAdminFn  = regexp.MustCompile(`([A-Za-z0-9_$]+)\(\{includeAdminDisabled:!0\}\)`)
	reMainJSTsd             = regexp.MustCompile(`function ([A-Za-z0-9_$]+)\(\)\{var a=([A-Za-z0-9_$]+)\(\),b=!!\(0,([A-Za-z0-9_$]+)\.useContext\)\(([A-Za-z0-9_$]+)\)\?\.userCredentials,c=a\.settings\.isScreenVisible\("App"\);a=!!a\.get\("commandSetupScript"\)\?\.enabled&&a\.settings\.isVisible\(([A-Za-z0-9_$]+)\.COMMAND_SETUP_SCRIPT\);return\{hasCredentials:b,isAppScreenVisible:c,hasCommandSetupScript:a,showEnvironmentsScreen:b\|\|c\|\|a\}\}`)
	reMainJSWsd             = regexp.MustCompile(`function ([A-Za-z0-9_$]+)\(\)\{var \{hasCredentials:a,isAppScreenVisible:b,showEnvironmentsScreen:c\}=([A-Za-z0-9_$]+)\(\),d=([A-Za-z0-9_$]+)\(\);if\(!c\)return null;d=chrome\.i18n\.getMessage\("4628739333107730901",\[d\.surfaceLower\]\);return ([A-Za-z0-9_$]+)\.createElement\(([A-Za-z0-9_$]+),\{title:([A-Za-z0-9_$]+)\("Credentials"\),description:d\},b&&([A-Za-z0-9_$]+)\.createElement\(([A-Za-z0-9_$]+),null\),a&&([A-Za-z0-9_$]+)\.createElement\(([A-Za-z0-9_$]+),null\),([A-Za-z0-9_$]+)\.createElement\(([A-Za-z0-9_$]+),\{screen:"Credentials"\}\),b&&([A-Za-z0-9_$]+)\.createElement\(([A-Za-z0-9_$]+),null\)\)\}`)
	reMainJSRemotePrefsHook = regexp.MustCompile(`(return\{getState:\(\)=>([A-Za-z0-9_$]+),onDidChange:([A-Za-z0-9_$]+)\.event\}\};function [A-Za-z0-9_$]+\(a\)\{)`)
	reMainJSMintProto       = regexp.MustCompile(`mintRemoteControlPairingSecret\(([A-Za-z0-9_$]+)\(([A-Za-z0-9_$]+),\{\}\)`)
	reMainJSUnpairProto     = regexp.MustCompile(`unpairRemoteControlDevice\(([A-Za-z0-9_$]+)\(([A-Za-z0-9_$]+),\{clientInstanceId:`)
	reMainJSRemoteRpcHook   = regexp.MustCompile(`(hostPairingEnabled:[A-Za-z0-9_$]+\.hostPairingEnabled\}\}finally\{[A-Za-z0-9_$]+\(\)\}\}\),[A-Za-z0-9_$]+;)((?:[A-Za-z0-9_$]+=|return)\{handleCascadeUserInteraction:)`)
	reMainJSAgentFinished   = regexp.MustCompile(`if\(l\(p,([A-Za-z0-9_$]+)\(t\)\?\?void 0\)\)continue;f\.cascadeDone&&g\?\.\(\{soundFile:f\.cascadeDone\}\);\s*let u=t\.annotations\?\.coordinator\?`)
)

// TransformMainJSForWindowsDesktop applies an in-memory Windows desktop runtime
// transform to web/generated/main.js without mutating any files on disk in web/.
//
//  1. Guards Android's touchInput.enabled (UL()) gate with !window.__AG_DESKTOP_PLATFORM__
//     so desktop Enter-to-send, hover tooltips, and popovers work natively at all 54 call sites.
//  2. Routes loopback sidecar iframes (Swarm, Device Hub, Compose Preview) through
//     window.__agRewriteSidecarUrl -> same-origin /__paragrav_sidecar/<port>/* so
//     SameSite=Strict sidecar cookies & subresource stylesheets/scripts never 401.
//  3. Replaces hardcoded Android "/storage/emulated/0" folder picker defaults with
//     the user's real Windows home directory (window.__APP_CONFIG__.userHome).
//  4. Unlocks upstream Antigravity Desktop native Remote Control (psd/osd under
//     Settings -> SYSTEM -> Environments and window.__agNativeRemote{Prefs,Rpc}
//     bridges for Settings -> SYSTEM -> Remote) so Paragrav Android scans the
//     official https://antigravity.google/remote/r/<instanceId> WebRTC QR code.
func TransformMainJSForWindowsDesktop(raw []byte) []byte {
	out := raw
	if bytes.Contains(out, mainJSTouchGateOld) && !bytes.Contains(out, mainJSTouchGateNew) {
		out = bytes.ReplaceAll(out, mainJSTouchGateOld, mainJSTouchGateNew)
	}
	if bytes.Contains(out, mainJSAndroidAppOld) {
		out = bytes.ReplaceAll(out, mainJSAndroidAppOld, mainJSAndroidAppNew)
	}
	if bytes.Contains(out, mainJSAGAndroidOld) {
		out = bytes.ReplaceAll(out, mainJSAGAndroidOld, mainJSAGAndroidNew)
	}
	if bytes.Contains(out, mainJSSidecarOld) && !bytes.Contains(out, mainJSSidecarNew) {
		out = bytes.ReplaceAll(out, mainJSSidecarOld, mainJSSidecarNew)
	} else if !bytes.Contains(out, []byte("window.__agRewriteSidecarUrl")) {
		out = reMainJSSidecar.ReplaceAll(out, []byte(`let $1=document.createElement("iframe");try{$2($3,2,window.__agRewriteSidecarUrl?window.__agRewriteSidecarUrl($4):$4)}catch`))
	}
	if bytes.Contains(out, mainJSOpenNewTabOld) {
		out = bytes.ReplaceAll(out, mainJSOpenNewTabOld, mainJSOpenNewTabNew)
	} else {
		out = reMainJSOpenNewTab.ReplaceAll(out, []byte(`$1=void 0;`))
	}
	if bytes.Contains(out, mainJSAddFolderOld) {
		out = bytes.ReplaceAll(out, mainJSAddFolderOld, mainJSAddFolderNew)
	}
	if bytes.Contains(out, mainJSEmulatedSlashDQ) {
		out = bytes.ReplaceAll(out, mainJSEmulatedSlashDQ, mainJSWinDefaultDirExpr)
	}
	if bytes.Contains(out, mainJSEmulatedDQ) {
		out = bytes.ReplaceAll(out, mainJSEmulatedDQ, mainJSWinDefaultDirExpr)
	}
	if bytes.Contains(out, mainJSEmulatedSlashSQ) {
		out = bytes.ReplaceAll(out, mainJSEmulatedSlashSQ, mainJSWinDefaultDirExpr)
	}
	if bytes.Contains(out, mainJSEmulatedSQ) {
		out = bytes.ReplaceAll(out, mainJSEmulatedSQ, mainJSWinDefaultDirExpr)
	}
	if bytes.Contains(out, mainJSRemoteFlagCheckOld) && !bytes.Contains(out, mainJSRemoteFlagCheckNew) {
		out = bytes.ReplaceAll(out, mainJSRemoteFlagCheckOld, mainJSRemoteFlagCheckNew)
	} else if !bytes.Contains(out, []byte(`==="remote-control-setting-enabled"`)) {
		out = reMainJSRemoteFlagCheck.ReplaceAll(out, []byte(`${0}||${1}==="remote-control-setting-enabled"`))
	}
	if bytes.Contains(out, mainJSRemoteFlagListOld) && !bytes.Contains(out, mainJSRemoteFlagListNew) {
		out = bytes.ReplaceAll(out, mainJSRemoteFlagListOld, mainJSRemoteFlagListNew)
	}
	if bytes.Contains(out, mainJSRemoteFeatureOld) {
		out = bytes.ReplaceAll(out, mainJSRemoteFeatureOld, mainJSRemoteFeatureNew)
	} else {
		out = reMainJSRemoteFeature.ReplaceAll(out, mainJSRemoteFeatureNew)
	}
	if bytes.Contains(out, mainJSTsdOld) {
		out = bytes.ReplaceAll(out, mainJSTsdOld, mainJSTsdNew)
	} else if !bytes.Contains(out, []byte("showEnvironmentsScreen:b||c||a||d")) {
		if mInc := reMainJSIncludeAdminFn.FindSubmatch(out); mInc != nil {
			incFn := string(mInc[1])
			out = reMainJSTsd.ReplaceAll(out, []byte(`function $1(){var a=$2(),b=!!(0,$3.useContext)($4)?.userCredentials,c=a.settings.isScreenVisible("App"),d=`+incFn+`({includeAdminDisabled:!0});a=!!a.get("commandSetupScript")?.enabled&&a.settings.isVisible($5.COMMAND_SETUP_SCRIPT);return{hasCredentials:b,isAppScreenVisible:c,hasCommandSetupScript:a,showEnvironmentsScreen:b||c||a||d}}`))
		}
	}
	if bytes.Contains(out, mainJSWsdOld) {
		out = bytes.ReplaceAll(out, mainJSWsdOld, mainJSWsdNew)
	} else if reMainJSWsd.Match(out) {
		if mInc := reMainJSIncludeAdminFn.FindSubmatch(out); mInc != nil {
			incFn := string(mInc[1])
			out = reMainJSWsd.ReplaceAll(out, []byte(`function $1(){var {hasCredentials:a,isAppScreenVisible:b,showEnvironmentsScreen:c}=$2(),d=$3(),f=`+incFn+`({includeAdminDisabled:!0});if(!c)return null;d=chrome.i18n.getMessage("4628739333107730901",[d.surfaceLower]);return $4.createElement($5,{title:$6("Credentials"),description:d},(b||f)&&$7.createElement($8,null),a&&$9.createElement($10,null),$11.createElement($12,{screen:"Credentials"}),b&&$13.createElement($14,null))}`))
		}
	}
	if bytes.Contains(out, mainJSRemoteSearchOld) {
		out = bytes.ReplaceAll(out, mainJSRemoteSearchOld, mainJSRemoteSearchNew)
	}
	if bytes.Contains(out, mainJSRemotePrefsHookOld) && !bytes.Contains(out, mainJSRemotePrefsHookNew) {
		out = bytes.ReplaceAll(out, mainJSRemotePrefsHookOld, mainJSRemotePrefsHookNew)
	} else if !bytes.Contains(out, []byte("window.__agNativeRemotePrefs=")) {
		const prefsPrefix = `try{if(typeof window!=="undefined"){window.__agNativeRemotePrefs={getEnabled:()=>!!$2.getPrefValue(mj.REMOTE_CONTROL_ENABLED),setEnabled:v=>$2.setPrefValue(mj.REMOTE_CONTROL_ENABLED,!!v),getHostname:()=>String($2.getPrefValue(mj.REMOTE_CONTROL_HOSTNAME)||""),setHostname:v=>$2.setPrefValue(mj.REMOTE_CONTROL_HOSTNAME,String(v||"")),onDidChange:$3.event};}}catch(_){}`
		prefEnum := `mj`
		if bytes.Contains(out, []byte(`ij.REMOTE_CONTROL_ENABLED`)) && !bytes.Contains(out, []byte(`mj.REMOTE_CONTROL_ENABLED`)) {
			prefEnum = `ij`
		}
		repl := strings.ReplaceAll(prefsPrefix, "mj.", prefEnum+".") + `$1`
		out = reMainJSRemotePrefsHook.ReplaceAll(out, []byte(repl))
	}
	if bytes.Contains(out, mainJSRemoteRpcHookOld) && !bytes.Contains(out, mainJSRemoteRpcHookNew) {
		out = bytes.ReplaceAll(out, mainJSRemoteRpcHookOld, mainJSRemoteRpcHookNew)
	} else if !bytes.Contains(out, []byte("window.__agNativeRemoteRpc=")) {
		encFn, mintMsg, unpairMsg := "Ec", "oga", "nga"
		if mMint := reMainJSMintProto.FindSubmatch(out); mMint != nil {
			encFn, mintMsg = string(mMint[1]), string(mMint[2])
		}
		if mUnp := reMainJSUnpairProto.FindSubmatch(out); mUnp != nil {
			unpairMsg = string(mUnp[2])
		}
		hook := `try{if(typeof window!=="undefined"){window.__agNativeRemoteRpc={getRemoteControlInfo:A,mintRemoteControlPairingSecret:async z=>n(B=>B.mintRemoteControlPairingSecret(` + encFn + `(` + mintMsg + `,{}),z?.signal?{timeoutMs:1E4,signal:z.signal}:{timeoutMs:1E4})),unpairRemoteControlDevice:async z=>n(async B=>{var D=e,E=e;try{E(await D(B.unpairRemoteControlDevice(` + encFn + `(` + unpairMsg + `,{clientInstanceId:z}),{timeoutMs:15E3})))}finally{D()}})};}}catch(_){}`
		out = reMainJSRemoteRpcHook.ReplaceAll(out, []byte(`${1}`+hook+`${2}`))
	}
	if bytes.Contains(out, mainJSAgentFinishedGateOld) && !bytes.Contains(out, mainJSAgentFinishedGateNew) {
		out = bytes.ReplaceAll(out, mainJSAgentFinishedGateOld, mainJSAgentFinishedGateNew)
	} else if !bytes.Contains(out, []byte("window.__agAgentNotifications?.isHostForeground")) {
		out = reMainJSAgentFinished.ReplaceAll(out, []byte(`if((window.__agAgentNotifications?.isHostForeground?window.__agAgentNotifications.isHostForeground():(typeof document!=="undefined"&&document.visibilityState==="visible"&&document.hasFocus()))||l(p,$1(t)??void 0))continue;f.cascadeDone&&g?.({soundFile:f.cascadeDone});let u=t.annotations?.coordinator?`))
	}
	return out
}

// TransformBridgeCoreJSForWindowsDesktop replaces Android's '/storage/emulated/0'
// fallback in generated/bridge.core.js in-memory without touching web/ on disk.
func TransformBridgeCoreJSForWindowsDesktop(raw []byte) []byte {
	out := raw
	if bytes.Contains(out, mainJSEmulatedSlashSQ) {
		out = bytes.ReplaceAll(out, mainJSEmulatedSlashSQ, mainJSWinDefaultDirExpr)
	}
	if bytes.Contains(out, mainJSEmulatedSQ) {
		out = bytes.ReplaceAll(out, mainJSEmulatedSQ, mainJSWinDefaultDirExpr)
	}
	if bytes.Contains(out, mainJSEmulatedSlashDQ) {
		out = bytes.ReplaceAll(out, mainJSEmulatedSlashDQ, mainJSWinDefaultDirExpr)
	}
	if bytes.Contains(out, mainJSEmulatedDQ) {
		out = bytes.ReplaceAll(out, mainJSEmulatedDQ, mainJSWinDefaultDirExpr)
	}
	return out
}

var fingerprintFiles = []string{
	".web_installed",
	"index.html",
	"jetbox.css",
	"compiled_tailwind.css",
	"prism_bundle.js",
	"generated/main.js",
	"generated/bridge.core.js",
}

var fingerprintDirs = []string{
	"generated",
	"generated/boot",
	"generated/patches",
	"i18n",
}

var extToMIME = map[string]string{
	".js":    "application/javascript; charset=utf-8",
	".mjs":   "application/javascript; charset=utf-8",
	".css":   "text/css; charset=utf-8",
	".html":  "text/html; charset=utf-8",
	".htm":   "text/html; charset=utf-8",
	".json":  "application/json; charset=utf-8",
	".png":   "image/png",
	".jpg":   "image/jpeg",
	".jpeg":  "image/jpeg",
	".svg":   "image/svg+xml; charset=utf-8",
	".webp":  "image/webp",
	".gif":   "image/gif",
	".ico":   "image/x-icon",
	".mp3":   "audio/mpeg",
	".wav":   "audio/wav",
	".woff2": "font/woff2",
	".woff":  "font/woff",
	".ttf":   "font/ttf",
}

// MIMEForFilename maps common Paragrav web asset extensions to exact MIME types.
func MIMEForFilename(name string) string {
	ext := strings.ToLower(filepath.Ext(name))
	if mime, ok := extToMIME[ext]; ok {
		return mime
	}
	return "application/octet-stream"
}

// ComputeWebAssetVersion mirrors LocalAssetServer.computeAssetVersion: produces
// a deterministic "<versionCode>-<12hex>" fingerprint over web/ metadata and
// embedded desktop asset hash.
func ComputeWebAssetVersion(webDir string, appVersionCode int, desktopAssetHash string) string {
	var sb strings.Builder
	sb.Grow(512)
	sb.WriteString(fmt.Sprintf("vc=%d;desk=%s;tx=%s", appVersionCode, desktopAssetHash, mainJSTransformRevision))

	if webDir != "" {
		if info, err := os.Stat(webDir); err == nil && info.IsDir() {
			for _, rel := range fingerprintFiles {
				appendFileStat(&sb, rel, filepath.Join(webDir, filepath.FromSlash(rel)))
			}
			for _, relDir := range fingerprintDirs {
				dirPath := filepath.Join(webDir, filepath.FromSlash(relDir))
				entries, err := os.ReadDir(dirPath)
				if err != nil || len(entries) == 0 {
					continue
				}
				names := make([]string, 0, len(entries))
				for _, e := range entries {
					if e.IsDir() {
						continue
					}
					lower := strings.ToLower(e.Name())
					if strings.HasSuffix(lower, ".js") || strings.HasSuffix(lower, ".mjs") || strings.HasSuffix(lower, ".css") {
						names = append(names, e.Name())
					}
				}
				sort.Strings(names)
				for _, name := range names {
					appendFileStat(&sb, relDir+"/"+name, filepath.Join(dirPath, name))
				}
			}
		}
	}

	sum := sha256.Sum256([]byte(sb.String()))
	return fmt.Sprintf("%d-%s", appVersionCode, hex.EncodeToString(sum[:6]))
}

func appendFileStat(sb *strings.Builder, label, absPath string) {
	info, err := os.Stat(absPath)
	if err != nil || info.IsDir() {
		return
	}
	sb.WriteByte('|')
	sb.WriteString(label)
	sb.WriteByte(':')
	sb.WriteString(fmt.Sprintf("%d:%d", info.Size(), info.ModTime().UnixMilli()))
}

// IsCacheableStaticAsset returns true for immutable cacheable web asset types.
func IsCacheableStaticAsset(p string) bool {
	if p == "" {
		return false
	}
	lower := strings.ToLower(p)
	for _, ext := range []string{
		".js", ".mjs", ".css", ".woff2", ".woff", ".ttf",
		".svg", ".png", ".jpg", ".jpeg", ".webp", ".gif", ".ico",
	} {
		if strings.HasSuffix(lower, ext) {
			return true
		}
	}
	return false
}

// SanitizeVersionToken accepts only non-empty [A-Za-z0-9._-] tokens up to 64 chars.
func SanitizeVersionToken(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > 64 {
		return ""
	}
	for i := 0; i < len(trimmed); i++ {
		c := trimmed[i]
		ok := (c >= 'a' && c <= 'z') ||
			(c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') ||
			c == '.' || c == '_' || c == '-'
		if !ok {
			return ""
		}
	}
	return trimmed
}

// ExtractVersionToken extracts and validates the "v" query parameter from rawQuery.
func ExtractVersionToken(rawQuery string) string {
	if rawQuery == "" {
		return ""
	}
	for _, part := range strings.Split(rawQuery, "&") {
		eq := strings.IndexByte(part, '=')
		if eq <= 0 {
			continue
		}
		if part[:eq] == "v" {
			return SanitizeVersionToken(part[eq+1:])
		}
	}
	return ""
}

func resolveCacheControl(urlPath, rawQuery string) string {
	if urlPath == "" || urlPath == "/" {
		return cacheControlNoStore
	}
	lower := strings.ToLower(urlPath)
	if strings.HasSuffix(lower, ".html") || strings.HasSuffix(lower, ".htm") {
		return cacheControlNoStore
	}
	if IsCacheableStaticAsset(lower) && ExtractVersionToken(rawQuery) != "" {
		return cacheControlImmutable
	}
	return cacheControlNoStore
}

// tryServeWebStatic serves a static file from WebDir if it safely resolves to a
// readable regular file inside WebDir. Returns true if a response was written.
func (s *Server) tryServeWebStatic(w http.ResponseWriter, r *http.Request) bool {
	if s.opts.WebDir == "" || s.webDirCanon == "" {
		return false
	}
	urlPath := r.URL.Path
	if urlPath == "" || urlPath == "/" {
		return false
	}
	// Reject raw traversal tokens before cleaning.
	if strings.Contains(urlPath, "..") || strings.ContainsRune(urlPath, '\\') || strings.ContainsRune(urlPath, 0) {
		return false
	}
	rel := strings.TrimPrefix(urlPath, "/")
	cleaned := filepath.Clean(filepath.FromSlash(rel))
	if cleaned == "." || cleaned == "" || strings.HasPrefix(cleaned, "..") || filepath.IsAbs(cleaned) {
		return false
	}

	target := filepath.Join(s.opts.WebDir, cleaned)
	info, err := os.Stat(target)
	if err != nil || info.IsDir() {
		return false
	}

	canonTarget, err := filepath.EvalSymlinks(target)
	if err != nil {
		return false
	}
	if !isPathInsideRoot(s.webDirCanon, canonTarget) {
		return false
	}

	if strings.EqualFold(filepath.ToSlash(cleaned), "generated/main.js") {
		return s.serveTransformedMainJS(w, r, urlPath, canonTarget, info)
	}
	if strings.EqualFold(filepath.ToSlash(cleaned), "generated/bridge.core.js") {
		return s.serveTransformedStaticJS(w, r, urlPath, canonTarget, info, TransformBridgeCoreJSForWindowsDesktop)
	}

	f, err := os.Open(canonTarget)
	if err != nil {
		return false
	}
	defer f.Close()

	baseURL, _ := s.effectiveBaseAndPort(r)
	w.Header().Set("Access-Control-Allow-Origin", baseURL)
	w.Header().Set("Vary", "Origin")
	w.Header().Set("Content-Type", MIMEForFilename(info.Name()))

	cc := resolveCacheControl(urlPath, r.URL.RawQuery)
	w.Header().Set("Cache-Control", cc)
	if cc == cacheControlImmutable {
		if ver := ExtractVersionToken(r.URL.RawQuery); ver != "" {
			etag := `"` + ver + `"`
			w.Header().Set("ETag", etag)
			if r.Header.Get("If-None-Match") == etag {
				w.WriteHeader(http.StatusNotModified)
				return true
			}
		}
	}

	w.Header().Set("Content-Length", fmt.Sprintf("%d", info.Size()))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = io.Copy(w, f)
	}
	return true
}

func (s *Server) serveTransformedMainJS(w http.ResponseWriter, r *http.Request, urlPath, canonTarget string, info os.FileInfo) bool {
	baseURL, _ := s.effectiveBaseAndPort(r)
	w.Header().Set("Access-Control-Allow-Origin", baseURL)
	w.Header().Set("Vary", "Origin")
	w.Header().Set("Content-Type", MIMEForFilename(info.Name()))

	cc := resolveCacheControl(urlPath, r.URL.RawQuery)
	w.Header().Set("Cache-Control", cc)
	if cc == cacheControlImmutable {
		if ver := ExtractVersionToken(r.URL.RawQuery); ver != "" {
			etag := `"` + ver + `-` + mainJSTransformRevision + `"`
			w.Header().Set("ETag", etag)
			if r.Header.Get("If-None-Match") == etag {
				w.WriteHeader(http.StatusNotModified)
				return true
			}
		}
	}

	modUnix := info.ModTime().UnixNano()
	size := info.Size()

	s.mainJSCacheMu.RLock()
	cached := s.mainJSCacheBytes
	hit := cached != nil && s.mainJSCachePath == canonTarget && s.mainJSCacheSize == size && s.mainJSCacheModUnix == modUnix
	s.mainJSCacheMu.RUnlock()

	if !hit {
		raw, err := os.ReadFile(canonTarget)
		if err != nil {
			return false
		}
		transformed := TransformMainJSForWindowsDesktop(raw)
		s.mainJSCacheMu.Lock()
		s.mainJSCachePath = canonTarget
		s.mainJSCacheSize = size
		s.mainJSCacheModUnix = modUnix
		s.mainJSCacheBytes = transformed
		cached = transformed
		s.mainJSCacheMu.Unlock()
	}

	w.Header().Set("Content-Length", fmt.Sprintf("%d", len(cached)))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(cached)
	}
	return true
}

func (s *Server) serveTransformedStaticJS(w http.ResponseWriter, r *http.Request, urlPath, canonTarget string, info os.FileInfo, transform func([]byte) []byte) bool {
	baseURL, _ := s.effectiveBaseAndPort(r)
	w.Header().Set("Access-Control-Allow-Origin", baseURL)
	w.Header().Set("Vary", "Origin")
	w.Header().Set("Content-Type", MIMEForFilename(info.Name()))

	cc := resolveCacheControl(urlPath, r.URL.RawQuery)
	w.Header().Set("Cache-Control", cc)
	if cc == cacheControlImmutable {
		if ver := ExtractVersionToken(r.URL.RawQuery); ver != "" {
			etag := `"` + ver + `-` + mainJSTransformRevision + `"`
			w.Header().Set("ETag", etag)
			if r.Header.Get("If-None-Match") == etag {
				w.WriteHeader(http.StatusNotModified)
				return true
			}
		}
	}

	raw, err := os.ReadFile(canonTarget)
	if err != nil {
		return false
	}
	transformed := transform(raw)
	w.Header().Set("Content-Length", fmt.Sprintf("%d", len(transformed)))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(transformed)
	}
	return true
}

func isPathInsideRoot(rootCanon, targetCanon string) bool {
	rel, err := filepath.Rel(rootCanon, targetCanon)
	if err != nil {
		return false
	}
	if rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	return true
}

func (s *Server) handleEmbeddedAsset(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/__paragrav_assets/")
	if name == "" || strings.Contains(name, "/") || strings.Contains(name, "\\") || strings.Contains(name, "..") {
		http.NotFound(w, r)
		return
	}
	data, err := assets.FS.ReadFile(name)
	if err != nil {
		http.NotFound(w, r)
		return
	}

	baseURL, _ := s.effectiveBaseAndPort(r)
	w.Header().Set("Access-Control-Allow-Origin", baseURL)
	w.Header().Set("Vary", "Origin")
	w.Header().Set("Content-Type", MIMEForFilename(name))

	cc := resolveCacheControl("/"+name, r.URL.RawQuery)
	w.Header().Set("Cache-Control", cc)
	if cc == cacheControlImmutable {
		if ver := ExtractVersionToken(r.URL.RawQuery); ver != "" {
			etag := `"` + ver + `"`
			w.Header().Set("ETag", etag)
			if r.Header.Get("If-None-Match") == etag {
				w.WriteHeader(http.StatusNotModified)
				return
			}
		}
	}
	w.Header().Set("Content-Length", fmt.Sprintf("%d", len(data)))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(data)
	}
}
