package webpatch

import (
	"fmt"
	"os"
	"regexp"
	"strings"
)

const (
	// ByokValueMin and ByokValueMax define the BYOK custom-API-key placeholder enum
	// range 2500..2649 (PLACEHOLDER_M1500..PLACEHOLDER_M1649). Value 2650
	// (PLACEHOLDER_M1650) is the synthetic Hybrid Orchestrator row (audit V20).
	ByokValueMin = 2500
	ByokValueMax = 2649
)

func byokValueRangeJS(expr string) string {
	return fmt.Sprintf(`(typeof %s.value==="number"&&%s.value>=%d&&%s.value<=%d)`, expr, expr, ByokValueMin, expr, ByokValueMax)
}

func submatchGroup(s string, idx []int, group int) string {
	st, en := idx[2*group], idx[2*group+1]
	if st < 0 || en < st {
		return ""
	}
	return s[st:en]
}

// Compiled regexes for patches 1..12.
var (
	reAppearanceHookV211 = regexp.MustCompile(`(var\s+[A-Za-z0-9_$]+=[A-Za-z0-9_$]+!==3,\s*[A-Za-z0-9_$]+=[A-Za-z0-9_$]+!==2,\s*[A-Za-z0-9_$]+=[A-Za-z0-9_$]+=>\s*[A-Za-z0-9_$]+=>\{[^}]{0,400}\};)`)
	reAppearanceHookV233 = MustCompileBackref(`([A-Za-z0-9_$]+=[A-Za-z0-9_$]+!==3;(?:var\s+)?[A-Za-z0-9_$]+=[A-Za-z0-9_$]+!==2;)(?=return\s+[A-Za-z0-9_$]+\.createElement\([^,]+,null,\s*[A-Za-z0-9_$]+\.createElement\([^,]+,\{title:"Appearance")`, false)
	reAppearanceTheme    = regexp.MustCompile(`(?s)([A-Za-z0-9_$]+)\.createElement\(([A-Za-z0-9_$]+),\{label:"Theme",.*?onSelect:[A-Za-z0-9_$]+\}\)`)
	reRightElement       = regexp.MustCompile(`rightElement:`)
	reSwitchPair         = regexp.MustCompile(`([A-Za-z0-9_$]+)\.createElement\(([A-Za-z0-9_$]+),\{label:[^}]+,rightElement:[A-Za-z0-9_$]+\.createElement\(([A-Za-z0-9_$]+),\{checked:`)

	reVoiceExpV239 = MustCompileBackref(`([A-Za-z0-9_$]+)\|\|\(\1=([A-Za-z0-9_$]+)\(this\.stateProvider,([A-Za-z0-9_$]+)=>\(\3=\3\[([A-Za-z0-9_$]+)\]\)\?!\3\.disabled:!1\),this\.experimentEnabledProviders\.set\(\4,\1\)\)`, false)
	reVoiceExpOld  = MustCompileBackref(`c\|\|\(c=([A-Za-z0-9_$]+)\(a\.stateProvider,([A-Za-z0-9_$]+)=>\(\2=\2\[b\]\)\?!\2\.disabled:!1\),a\.experimentEnabledProviders\.set\(b,c\)\)`, false)
	reVoiceMicV241 = MustCompileBackref(`(var ([A-Za-z0-9_$]+)=([A-Za-z0-9_$]+)\.length===0\|\|\3\.some\(([A-Za-z0-9_$]+)=>\4\.kind==="audioinput"\);\s*[A-Za-z0-9_$]+\.set\(d,\2\);)g\(\2\)(.*?\[d,a,b\]\);)return a&&c&&\(d===void 0\|\|f\)\};`, true)
	reVoiceMicV239 = MustCompileBackref(`(var ([A-Za-z0-9_$]+)=([A-Za-z0-9_$]+)\.length===0\|\|\3\.some\(([A-Za-z0-9_$]+)=>\4\.kind==="audioinput"\);)b\(\2\)(.*?\[c,g,d\]\);)return c&&f&&\(!g\|\|a\)\};`, true)
	reVoiceRPCV233 = MustCompileBackref(`streamAudioTranscription:\(\.\.\.([A-Za-z0-9_$]+)\)=>\s*([A-Za-z0-9_$]+)\(([A-Za-z0-9_$]+)=>\s*\3\.streamAudioTranscription\(\.\.\.\1\)\),\s*sendAudioChunk:async\s+([A-Za-z0-9_$]+)=>\s*\2\(async\s+([A-Za-z0-9_$]+)=>\s*\5\.sendAudioChunk\(\4\)\),\s*endAudioSession:async\s+([A-Za-z0-9_$]+)=>\s*\2\(async\s+([A-Za-z0-9_$]+)=>\s*\7\.endAudioSession\(\6\)\),`, false)
	reVoiceMicCtrl = regexp.MustCompile(`(async function [A-Za-z0-9_$]+\(a,b\)\{)(var c=e,d=e;try\{let f=typeof b==="string"\|\|b===void 0\?\{deviceId:b,autoGainControl:!1\}:b)`)

	reTermSandboxV240 = regexp.MustCompile(`(\[[A-Za-z0-9_$]+\.ENABLE_TERMINAL_SANDBOX\]):!0,(\s*)(\[[A-Za-z0-9_$]+\.CASCADE_AUTO_EXECUTION_POLICY\]):([A-Za-z0-9_$]+)\.CascadeCommandsAutoExecution\.(?:PROCEED_IN_SANDBOX|AUTO)`)
	reTermSandbox     = regexp.MustCompile(`enableTerminalSandbox:!0,(\s*)cascadeAutoExecutionPolicy:([A-Za-z0-9_$]+)\.CascadeCommandsAutoExecution\.(?:PROCEED_IN_SANDBOX|AUTO)`)
	reSandboxMode     = regexp.MustCompile(`sandboxMode:!0,(\s*)autoExecutionPolicy:([A-Za-z0-9_$]+)\.CascadeCommandsAutoExecution\.(?:PROCEED_IN_SANDBOX|AUTO)`)

	reMcpPlugins = MustCompileBackref(
		`getAvailableCascadePlugins:async\s+([A-Za-z0-9_$]+)=>\s*([A-Za-z0-9_$]+)\(([A-Za-z0-9_$]+)=>\s*\3\.getAvailableCascadePlugins\(([A-Za-z0-9_$]+)\(([A-Za-z0-9_$]+),\1\)\)\),\s*`+
			`getBuildWithGooglePlugins:async\(\)=>\s*\2\(([A-Za-z0-9_$]+)=>\s*\6\.getBuildWithGooglePlugins\(\4\(([A-Za-z0-9_$]+),\s*\{\}\)\)\),\s*`+
			`downloadBuildWithGooglePlugin:async\s+([A-Za-z0-9_$]+)=>\s*\2\(async\s+([A-Za-z0-9_$]+)=>\s*\{var\s+([A-Za-z0-9_$]+)=\4\(([A-Za-z0-9_$]+)\);\10\.pluginId=\8\.uid;return\s+\9\.downloadBuildWithGooglePlugin\(\10\)\}\),\s*`+
			`deletePlugin:async\s+([A-Za-z0-9_$]+)=>\s*\2\(async\s+([A-Za-z0-9_$]+)=>\s*\{var\s+([A-Za-z0-9_$]+)=\4\(([A-Za-z0-9_$]+)\);\s*\14\.pluginId=\12\.pluginId;return\s+\13\.deletePlugin\(\14\)\}\)`,
		false,
	)

	reVoiceWorklet = regexp.MustCompile(`([A-Za-z0-9_$]+)\.audioWorklet\.addModule\("data:application/javascript;base64,"\+btoa\(([A-Za-z0-9_$]+)\)\)`)
	reVoiceGumV239 = MustCompileBackref(
		`(async function [A-Za-z0-9_$]+\(([A-Za-z0-9_$]+),([A-Za-z0-9_$]+),([A-Za-z0-9_$]+)\)\{var ([A-Za-z0-9_$]+)=[A-Za-z0-9_$]+,([A-Za-z0-9_$]+)=[A-Za-z0-9_$]+;try\{)`+
			`(var ([A-Za-z0-9_$]+)=[A-Za-z0-9_$]+\(\3\);)`+
			`if\(!\8\)\{\8=\{\.\.\.\2,deviceId:\{exact:"default"\}\};try\{return await \5\(navigator\.mediaDevices\.getUserMedia\(\{audio:\8\}\)\)\}catch\([A-Za-z0-9_$]+\)\{\6\(\);var ([A-Za-z0-9_$]+)=([A-Za-z0-9_$]+)\([A-Za-z0-9_$]+\);if\(\4\?\.\(\)\)throw [A-Za-z0-9_$]+;if\([A-Za-z0-9_$]+==="OverconstrainedError"\|\|[A-Za-z0-9_$]+==="NotFoundError"\)return navigator\.mediaDevices\.getUserMedia\(\{audio:\2\}\);if\([A-Za-z0-9_$]+!=="NotReadableError"&&[A-Za-z0-9_$]+!=="AbortError"\)throw [A-Za-z0-9_$]+;\6\(await \5\(new Promise\([A-Za-z0-9_$]+=>\{window\.setTimeout\([A-Za-z0-9_$]+,150\)\}\)\)\);if\(\4\?\.\(\)\)throw [A-Za-z0-9_$]+;return navigator\.mediaDevices\.getUserMedia\(\{audio:\8\}\)\}\}`,
		false,
	)
	reVoiceGumOld = MustCompileBackref(
		`(async function [A-Za-z0-9_$]+\(([A-Za-z0-9_$]+),([A-Za-z0-9_$]+),([A-Za-z0-9_$]+)\)\{var ([A-Za-z0-9_$]+)=[A-Za-z0-9_$]+,([A-Za-z0-9_$]+)=[A-Za-z0-9_$]+;try\{)`+
			`(let ([A-Za-z0-9_$]+)=[A-Za-z0-9_$]+\(\3\);)`+
			`if\(!\8\)return navigator\.mediaDevices\.getUserMedia\(\{audio:\2\}\);`,
		false,
	)

	reRemoteUIFlag    = MustCompileBackref(`(function [A-Za-z0-9_$]+\(([A-Za-z0-9_$]+),([A-Za-z0-9_$]+)\)\{)return\(\2=\2\.experiments\[\3\]\)\?!\2\.disabled:!1\}`, false)
	reRemoteAllFlags  = MustCompileBackref(`(function [A-Za-z0-9_$]+\(([A-Za-z0-9_$]+)\)\{var ([A-Za-z0-9_$]+)=\2\.experiments;)return Object\.keys\(\3\)\.filter\(([A-Za-z0-9_$]+)=>!\3\[\4\]\?\.disabled\)\}`, false)
	reMendelRetryV242 = MustCompileBackref(`(async function ([A-Za-z0-9_$]+)\(([A-Za-z0-9_$]+)\)\{[^}]{0,260}?if\(!\(([A-Za-z0-9_$]+)===void 0\|\|[A-Za-z0-9_$]+<\3\.appliedFetchSeq\)\)\{\3\.appliedFetchSeq=[A-Za-z0-9_$]+;var [A-Za-z0-9_$]+=\3\.loaded,[A-Za-z0-9_$]+=!\(\3\.isFlagsPending\?\.\(\)\?\?!1\);\3\.loaded=[A-Za-z0-9_$]+;\3\.flagOverrideSync\.retry\(\);[A-Za-z0-9_$]+===[A-Za-z0-9_$]+&&[A-Za-z0-9_$]+\(\3\.experiments,\4\)\|\|\3\.stateProvider\.setState\(\4\))(\}(?:\}(?:finally\{[A-Za-z0-9_$]+\(\)\})?\})?)`, false)
	reMendelRetryV240 = MustCompileBackref(`(async function ([A-Za-z0-9_$]+)\(([A-Za-z0-9_$]+)\)\{[^}]{0,260}?if\(!\(([A-Za-z0-9_$]+)===void 0\|\|[A-Za-z0-9_$]+<\3\.appliedFetchSeq\)\)\{\3\.appliedFetchSeq=[A-Za-z0-9_$]+;var [A-Za-z0-9_$]+=\3\.loaded;\3\.loaded=!0;\3\.flagOverrideSync\.retry\(\);[A-Za-z0-9_$]+===!0&&[A-Za-z0-9_$]+\(\3\.experiments,\4\)\|\|\3\.stateProvider\.setState\(\4\))(\}(?:\}(?:finally\{[A-Za-z0-9_$]+\(\)\})?\})?)`, false)
	reMendelRetryOld  = MustCompileBackref(`(async function ([A-Za-z0-9_$]+)\(([A-Za-z0-9_$]+)\)\{[^}]{0,260}?if\(([A-Za-z0-9_$]+)!==void 0\)\{var [A-Za-z0-9_$]+=\3\.loaded;\3\.loaded=!0;\3\.flagOverrideSync\.retry\(\);[A-Za-z0-9_$]+&&[A-Za-z0-9_$]+\(\3\.experiments,\4\)\|\|\3\.stateProvider\.setState\(\4\))(\}(?:\}(?:finally\{[A-Za-z0-9_$]+\(\)\})?\})?)`, false)
	reCloudStreamV239 = MustCompileBackref(
		`(function [A-Za-z0-9_$]+\(([A-Za-z0-9_$]+),([A-Za-z0-9_$]+),([A-Za-z0-9_$]+),([A-Za-z0-9_$]+),([A-Za-z0-9_$]+),([A-Za-z0-9_$]+)(?:,[A-Za-z0-9_$]+)?(?:,[A-Za-z0-9_$]+)?\)\{)`+
			"([A-Za-z0-9_$]+\\(\\{abort:\\3,(?:maxRetryTimeoutMs:[A-Za-z0-9_$]+,)?createStream:[A-Za-z0-9_$]+=>\\2\\.lsClient\\.projectUpdatesStream\\(\\{backend:\\4\\},\\{signal:[A-Za-z0-9_$]+\\}\\),onMessage:[A-Za-z0-9_$]+=>\\{[A-Za-z0-9_$]+\\.update\\.case===\"projectList\"\\?\\(\\6\\([A-Za-z0-9_$]+\\.update\\.value\\.projectIds\\),([A-Za-z0-9_$]+)\\(\\2\\)\\):[A-Za-z0-9_$]+\\.update\\.case===\"projectUpdatedId\"&&\\7&&\\7\\([A-Za-z0-9_$]+\\.update\\.value\\)\\},onError:[A-Za-z0-9_$]+=>\\{console\\.warn\\(`\\[ProjectUpdates\\] \\$\\{\\5\\} stream error:`,[A-Za-z0-9_$]+\\)(?:;return [A-Za-z0-9_$]+\\?\\.\\([A-Za-z0-9_$]+\\))?\\},onDisconnect:\\(\\)=>\\{console\\.warn\\(`\\[ProjectUpdates\\] \\$\\{\\5\\} disconnected`\\)\\}\\}\\))(\\})",
		false,
	)
	reCloudStreamOld = MustCompileBackref(
		`(function [A-Za-z0-9_$]+\(([A-Za-z0-9_$]+),([A-Za-z0-9_$]+)\)\{)([A-Za-z0-9_$]+\(\{abort:\3,createStream:[A-Za-z0-9_$]+=>\2\.lsClient\.projectUpdatesStream\(\{backend:2\},\{signal:[A-Za-z0-9_$]+\}\),onMessage:[A-Za-z0-9_$]+=>\{[A-Za-z0-9_$]+\.update\.case==="projectList"\?\(\2\.cloudProjectIds=[A-Za-z0-9_$]+\.update\.value\.projectIds,([A-Za-z0-9_$]+)\(\2\)\):[A-Za-z0-9_$]+\.update\.case==="projectUpdatedId"&&[A-Za-z0-9_$]+\(\2,[A-Za-z0-9_$]+\.update\.value\)\},onError:[A-Za-z0-9_$]+=>\{console\.warn\("\[ProjectUpdates\] Cloud stream error:",[A-Za-z0-9_$]+\)\},onDisconnect:\(\)=>\{console\.warn\("\[ProjectUpdates\] Cloud disconnected"\)\}\}\))(\})`,
		false,
	)
	reGhRepo = MustCompileBackref(`(([A-Za-z0-9_$]+)\("github/repo"\)\.then\([A-Za-z0-9_$]+=>\{([A-Za-z0-9_$]+)\.current=!0;[^}]+\}\)\.catch\(\(\)=>\s*\{)\3\.current=!0;`, false)

	reStreamResyncV235 = MustCompileBackref(
		`(async function [A-Za-z0-9_$]+\(([A-Za-z0-9_$]+),([A-Za-z0-9_$]+),([A-Za-z0-9_$]+),([A-Za-z0-9_$]+),([A-Za-z0-9_$]+)\)\{`+
			`var ([A-Za-z0-9_$]+)=e,([A-Za-z0-9_$]+)=e;try\{let \{initialStepsSlice:[^}]+\}=[^,]+,([A-Za-z0-9_$]+)=[A-Za-z0-9_$]+\(\3\),[^;]+;`+
			`for\(;!\5\.signal\.aborted;\)\{if\([A-Za-z0-9_$]+\)\{[^}]+\}let [A-Za-z0-9_$]+=[A-Za-z0-9_$]+\(\);[A-Za-z0-9_$]+\?\.\([A-Za-z0-9_$]+\);let ([A-Za-z0-9_$]+)=1E3;)`+
			`(try\{let ([A-Za-z0-9_$]+)=[A-Za-z0-9_$]+\([^.]+\.StreamAgentStateUpdatesRequestSchema,\s*\{[^}]+\}\)),([A-Za-z0-9_$]+)=\2\(\12,\{signal:\5\.signal\}\);var ([A-Za-z0-9_$]+)=!1;(for await\(let [A-Za-z0-9_$]+ of \7\(\13\)\)\{\8\(\);try\{)`+
			`(.*?\[consumeAgentStateStream\] streamAgentStateUpdates error:.*?if\(!\14\)break\})`+
			`\5\.signal\.aborted\|\|\8\(await \7\(([A-Za-z0-9_$]+)\(\10,\5\.signal\)\)\);`,
		true,
	)
	reStreamResyncV234 = MustCompileBackref(
		`(async function [A-Za-z0-9_$]+\(([A-Za-z0-9_$]+),([A-Za-z0-9_$]+),([A-Za-z0-9_$]+),([A-Za-z0-9_$]+),([A-Za-z0-9_$]+)\)\{`+
			`var ([A-Za-z0-9_$]+)=e,([A-Za-z0-9_$]+)=e;try\{let \{initialStepsSlice:[^}]+\}=[^,]+,([A-Za-z0-9_$]+)=[A-Za-z0-9_$]+\(\3\),[A-Za-z0-9_$]+=[A-Za-z0-9_$]+,[A-Za-z0-9_$]+=0;`+
			`for\(;!\5\.signal\.aborted;\)\{if\([A-Za-z0-9_$]+\)\{[^}]+\}let [A-Za-z0-9_$]+=[A-Za-z0-9_$]+\(\);[A-Za-z0-9_$]+\?\.\([A-Za-z0-9_$]+\);)`+
			`(try\{let ([A-Za-z0-9_$]+)=[A-Za-z0-9_$]+\([^.]+\.StreamAgentStateUpdatesRequestSchema,\{[^}]+\}\)),([A-Za-z0-9_$]+)=\2\(\11,\{signal:\5\.signal\}\);(for await\(let [A-Za-z0-9_$]+ of \7\(\12\)\)\{\8\(\);try\{)`+
			`(.*?\[consumeAgentStateStream\] streamAgentStateUpdates error:.*?if\(!([A-Za-z0-9_$]+)\)break\})`+
			`\5\.signal\.aborted\|\|\8\(await \7\(new Promise\(([A-Za-z0-9_$]+)=>setTimeout\(\16,1E3\)\)\)\);`,
		true,
	)
	reAgentStateSession = MustCompileBackref(
		`(function [A-Za-z0-9_$]+\(([A-Za-z0-9_$]+),([A-Za-z0-9_$]+),([A-Za-z0-9_$]+),([A-Za-z0-9_$]+)\)\{`+
			`var ([A-Za-z0-9_$]+)=new [A-Za-z0-9_$]+,([A-Za-z0-9_$]+)=[A-Za-z0-9_$]+\(\4\),([A-Za-z0-9_$]+)="",([A-Za-z0-9_$]+)=new AbortController;)`+
			`([A-Za-z0-9_$]+)\(\2,\4,([A-Za-z0-9_$]+)=>\{\7=\11;\6\.fire\(\11\)\},\9,\{\.\.\.\5,onSubscriberIdChanged:([A-Za-z0-9_$]+)=>\{\8=\12;\5\?\.onSubscriberIdChanged\?\.\(\12\)\}\}\)\.catch\(([A-Za-z0-9_$]+)=>\{\9\.signal\.aborted\|\|console\.error\("\[createAgentStateSession\] unexpected stream rejection:",String\(\13\)\)\}\);`+
			`return\{getState:\(\)=>\7,onDidChange:\6\.event,dispose:\(\)=>\{\9\.abort\("disposed"\);\6\.dispose\(\)\},requestPageUpdate:async ([A-Za-z0-9_$]+)=>\3\(([A-Za-z0-9_$]+)\(([A-Za-z0-9_$]+\.AgentStatePageUpdateRequestSchema),\{conversationId:\4,subscriberId:\8,stepPageBounds:\14\}\)\)\}\}`,
		false,
	)
	reOlderTopStateSetter = MustCompileBackref(
		`([A-Za-z0-9_$]+)=\(0,([A-Za-z0-9_$]+)\.useCallback\)\(([A-Za-z0-9_$]+)=>\{([A-Za-z0-9_$]+)\.current=\3;[A-Za-z0-9_$]+\(\3\)\},\[\]\)`,
		false,
	)
	reOlderTopErrorHandler = MustCompileBackref(
		`([A-Za-z0-9_$]+)=\(0,[A-Za-z0-9_$]+\.useCallback\)\(\(([A-Za-z0-9_$]+),([A-Za-z0-9_$]+),([A-Za-z0-9_$]+)\)=>\{\4\?\(([A-Za-z0-9_$]+)\.current=void 0,([A-Za-z0-9_$]+)\(\{phase:"error"\}\)\):\(([A-Za-z0-9_$]+)\(([A-Za-z0-9_$]+)\.current\),\6\(([A-Za-z0-9_$]+)\(\2,\3\)\)\)\},\[\9,\6\]\)`,
		false,
	)
	reOlderVisEffect = MustCompileBackref(
		`\(0,([A-Za-z0-9_$]+)\.useEffect\)\(\(\)=>\{if\(typeof document!=="undefined"\)\{var ([A-Za-z0-9_$]+)=\(\)=>\{document\.visibilityState==="hidden"\?\s*\(([A-Za-z0-9_$]+)\.current!==void 0&&\(cancelAnimationFrame\(\3\.current\),\3\.current=void 0\),clearTimeout\(([A-Za-z0-9_$]+)\.current\),\4\.current=void 0,([A-Za-z0-9_$]+)\.current=([A-Za-z0-9_$]+)\.current\):\(\5\.current=void 0,([A-Za-z0-9_$]+)\.current\|\|([A-Za-z0-9_$]+)\.current!==void 0\|\|([A-Za-z0-9_$]+)\(\)\)\};document\.addEventListener\("visibilitychange",\s*\2\);return\(\)=>\{document\.removeEventListener\("visibilitychange",\2\)\}\}\},\[\7,\9,\6\]\)`,
		false,
	)

	reComposerPlus = regexp.MustCompile(`(?s)((?:"aria-label":"Add context"|"chat-composer-attach").*?[A-Za-z0-9_$]+\.createElement\([A-Za-z0-9_$]+,\{side:[^,]+,align:[^,]+,)(finalFocus:[A-Za-z0-9_$]+\?[A-Za-z0-9_$]+:void 0)(,className:)`)

	reDefaultProjOpen   = MustCompileBackref(`(let ([A-Za-z0-9_$]+)=([A-Za-z0-9_$]+)\.showInteractiveFolderPicker,\s*([A-Za-z0-9_$]+)=\3\.recordError,\s*)([A-Za-z0-9_$]+)=b\?[^;]+:"/"([,;])`, false)
	reDefaultProjPicker = MustCompileBackref(`(\(\{isOpen:a,initialPath:b,onSelectFolder:c,onClose:d,fetchDirectoryContents:f,statPath:g,createDirectory:h\}\)=>\{)var \[k,l\]=\(0,([A-Za-z0-9_$]+)\.useState\)\(b\),\[m,n\]=\(0,\2\.useState\)\(([A-Za-z0-9_$]+)\(b\)\),`, false)

	// Mobile Project Settings constants and patterns.
	MobileProjectSettingsMarker   = `/*__agMobileProjectSettingsPatch*/`
	MobileProjectSettingsCases    = `case "Project General":case "Project Folders":case "Project Agent":`
	mobileProjectSettingsSwitchRe = regexp.MustCompile(
		`case "Project General":case "Project Folders":case "Project Agent":` +
			`return [A-Za-z0-9_$]+\.createElement\([A-Za-z0-9_$]+,null\);` +
			`case "Provide Feedback":return [A-Za-z0-9_$]+\.createElement\(`,
	)
	reNewFuncDecl = regexp.MustCompile(`(?:^|[\n;}])function [A-Za-z0-9_$]+\(`)
	reTec         = regexp.MustCompile(`(function [A-Za-z0-9_$]+\(a,b=!0\)\{)(if\([A-Za-z0-9_$]+\.includes\(a\)\)return ([A-Za-z0-9_$]+)\.createElement\([A-Za-z0-9_$]+,\{screen:a\}\);switch\(a\)\{case "Account":)`)
	reUgc         = regexp.MustCompile(`function ([A-Za-z0-9_$]+)\(\)\{var a=[A-Za-z0-9_$]+\(([A-Za-z0-9_$]+)\),b=[A-Za-z0-9_$]+\(([A-Za-z0-9_$]+)\),c=[A-Za-z0-9_$]+\(\),d=[A-Za-z0-9_$]+\(\),\{logEvent:f\}=[A-Za-z0-9_$]+\(\),\[g,h\]=[A-Za-z0-9_$]+\("main"\)`)
	reXecHdrV242  = MustCompileBackref(
		`(function [A-Za-z0-9_$]+\(\{isOpen:a=!0\}=\{\}\)\{var b=[A-Za-z0-9_$]+\(\),c=([A-Za-z0-9_$]+)\(\),d=([A-Za-z0-9_$]+)\(\),f=d\.settings\.isScreenVisible\("Provide Feedback"\);d=d\.get\("settings"\)\?\.navHeading;var \{sharedNavItems:g,globalScreens:h,workspaces:k,showWorkspacesSection:l\}=([A-Za-z0-9_$]+)\(\),m=g\.filter\(([A-Za-z0-9_$]+)=>\5!=="Account"\),n=[A-Za-z0-9_$]+\(h\),p=\[\.\.\.m,\.\.\.h,\.\.\.\(f\?\["Provide Feedback"\]:\[\]\)\],q=([A-Za-z0-9_$]+)\(!0\),r=[A-Za-z0-9_$]+\(([A-Za-z0-9_$]+)\),t=[A-Za-z0-9_$]+\(([A-Za-z0-9_$]+)\),\[u,v\]=\(0,([A-Za-z0-9_$]+)\.useState\)\(void 0\);p=p\.includes\(r\)\|\|g\.includes\(r\);t===void 0&&u!==void 0\?v\(void 0\):t!==void 0&&t!==u&&p&&\(v\(t\),q\.path\[0\]!==r&&q\.replace\(\[r\]\)\);)`+
			`r=q\.path\.length;p=\s*r===0;var x=q\.path\[0\]\?\?q\.exiting\[0\],y=x\?\.startsWith\("workspace:"\),\{navigateToScreen:A\}=([A-Za-z0-9_$]+)\(\),C=\(\)=>\{t!==void 0&&c\(([A-Za-z0-9_$]+)\(void 0\)\);q\.pop\(\)\}([,;])`,
		false,
	)
	reXecWsV242 = MustCompileBackref(`l&&([A-Za-z0-9_$]+)\.createElement\(\1\.Fragment,null,\1\.createElement\(([A-Za-z0-9_$]+),\{text:(?:"Workspaces"|[A-Za-z0-9_$]+)\}\)`, false)
	reXecHdr    = MustCompileBackref(
		`(var [A-Za-z0-9_$]+=\(\)=>\{var a=[A-Za-z0-9_$]+\(\),b=([A-Za-z0-9_$]+)\(\),c=([A-Za-z0-9_$]+)\(\)\.settings\.isScreenVisible\("Provide Feedback"\),\{sharedNavItems:d,globalScreens:f,workspaces:g,showWorkspacesSection:h\}=([A-Za-z0-9_$]+)\(\);`+
			`c=\[\.\.\.d\.filter\(([A-Za-z0-9_$]+)=>\5!=="Account"\),\.\.\.f,\.\.\.\(c\?\["Provide Feedback"\]:\[\]\)\];`+
			`var k=([A-Za-z0-9_$]+)\(!0\),l=[A-Za-z0-9_$]+\(([A-Za-z0-9_$]+)\),m=[A-Za-z0-9_$]+\(([A-Za-z0-9_$]+)\),\[n,p\]=\(0,([A-Za-z0-9_$]+)\.useState\)\(void 0\),q=c\.includes\(l\)\|\|d\.includes\(l\);`+
			`m===void 0&&n!==void 0\?p\(void 0\):m!==void 0&&m!==n&&q&&\(p\(m\),k\.path\[0\]!==l&&k\.replace\(\[l\]\)\);)`+
			`l=k\.path\.length;q=l===0;var r=k\.path\[0\]\?\?k\.exiting\[0\],t=r\?\.startsWith\("workspace:"\),(?:\{navigateToScreen:u\}=\s*[A-Za-z0-9_$]+\(\),)?\s*v=\s*\(\)=>\{m!==void 0&&b\(([A-Za-z0-9_$]+)\(void 0\)\);k\.pop\(\)\}([,;])`,
		false,
	)
	reXecWs  = MustCompileBackref(`h&&([A-Za-z0-9_$]+)\.createElement\(\1\.Fragment,null,\1\.createElement\(([A-Za-z0-9_$]+),\{text:(?:"Workspaces"|[A-Za-z0-9_$]+)\}\)`, false)
	reSg     = MustCompileBackref(`(?:var |,)\s*([A-Za-z0-9_$]+)=([A-Za-z0-9_$]+)\.setActiveScreen,[^;]+,\s*([A-Za-z0-9_$]+)=\2\.navigateToProjectScreen,\s*([A-Za-z0-9_$]+)=\2\.setContextProjectId,[^;]+,\s*([A-Za-z0-9_$]+)=a=>a\.settingsScreen\.selectedProjectId,\s*([A-Za-z0-9_$]+)=a=>a\.settingsScreen\.contextProjectId`, false)
	rePo     = MustCompileBackref(`([A-Za-z0-9_$]+)=([A-Za-z0-9_$]+)\(\),\{owningSidecar:[^;]+?([A-Za-z0-9_$]+)\(\1\.projectsStateProvider\)`, false)
	reUec    = regexp.MustCompile("function ([A-Za-z0-9_$]+)\\(\\{text:a,label:b,onClick:c\\}\\)\\{return [A-Za-z0-9_$]+\\.createElement\\(\"button\",\\{type:\"button\",\"data-testid\":`settings-nav-item-\\$\\{a\\}`")
	reLhc    = regexp.MustCompile(`[a-z]=([A-Za-z0-9_$]+)\(([A-Za-z0-9_$]+)\),[a-z]=([A-Za-z0-9_$]+)\([a-z]\.projectsStateProvider\),[a-z]=([A-Za-z0-9_$]+)\(\)`)
	reEhc    = regexp.MustCompile(`function ([A-Za-z0-9_$]+)\(\)\{var a=[A-Za-z0-9_$]+\(\),b=[A-Za-z0-9_$]+\(a\.projectsStateProvider\)`)
	reNavMid = regexp.MustCompile(`(\{navigateToScreen:u\}=\s*[A-Za-z0-9_$]+\(\),)`)

	reGoogleSyncFn = regexp.MustCompile(`async function ([A-Za-z0-9_$]+)\(\{agentService:a,store:b,`)
	reGoogleReset  = regexp.MustCompile(`a\(([A-Za-z0-9_$]+)\.util\.resetApiState\(\)\),a\(([A-Za-z0-9_$]+)\.util\.resetApiState\(\)\)(?:,a\(([A-Za-z0-9_$]+)\.util\.resetApiState\(\)\))?`)
)

// PatchAppearance (1/26) injects Desktop Mode toggle into Appearance settings.
func PatchAppearance(content string) (string, bool) {
	if strings.Contains(content, "Desktop Mode") || strings.Contains(content, "ag_desktop_mode") {
		fmt.Println("[web-patch] Desktop Mode toggle already present in main.js")
		return content, false
	}

	v2431HookTarget := `P=g!==3;var Q=g!==2,R=chrome.i18n.getMessage("8886642965462916654"),`
	v2431ThemeTarget := `a(ij.THEME_MODE)&&I.createElement("div",{ref:b},I.createElement(ZJc,{label:S,value:g,options:f,resolveOptionToDescription:w6e,resolveOptionToIconName:x6e,onSelect:m}))`
	if strings.Contains(content, v2431HookTarget) && strings.Contains(content, v2431ThemeTarget) {
		injectedHook := "var [isDesktop,setIsDesktop]=(0,I.useState)(()=>{" +
			"try{if(window.Android&&typeof window.Android.isDesktopMode==='function')return window.Android.isDesktopMode();" +
			"var s=localStorage.getItem('ag_desktop_mode');return s===null?!0:s==='true'}catch(_){return !0}});" +
			"var onDesktopToggle=(0,I.useCallback)(v=>{" +
			"setIsDesktop(v);try{localStorage.setItem('ag_desktop_mode',String(v));" +
			"if(window.Android&&typeof window.Android.setDesktopMode==='function')window.Android.setDesktopMode(window.__AG_NATIVE_BRIDGE_TOKEN__||'',v)}catch(_){}},[]);" +
			v2431HookTarget
		injectedTheme := v2431ThemeTarget +
			`,I.createElement("div",{id:"appearance-desktop-mode",className:"w-full"},` +
			`I.createElement(wW,{label:"Desktop Mode",description:"Use desktop viewport and user agent for the workspace",rightElement:I.createElement(LW,{checked:isDesktop,onCheckedChange:onDesktopToggle})}))`
		content = strings.Replace(content, v2431HookTarget, injectedHook, 1)
		content = strings.Replace(content, v2431ThemeTarget, injectedTheme, 1)
		fmt.Println("[web-patch] Successfully patched Desktop Mode into Appearance (v2.43.1 react=I, row=wW/LW)")
		return content, true
	}

	v243HookTarget := `P=g!==3;var Q=g!==2,R=chrome.i18n.getMessage("8886642965462916654"),`
	v243ThemeTarget := `a(ij.THEME_MODE)&&I.createElement("div",{ref:b},I.createElement(XJc,{label:S,value:g,options:f,resolveOptionToDescription:Y5e,resolveOptionToIconName:Z5e,onSelect:m}))`
	if strings.Contains(content, v243HookTarget) && strings.Contains(content, v243ThemeTarget) {
		injectedHook := "var [isDesktop,setIsDesktop]=(0,I.useState)(()=>{" +
			"try{if(window.Android&&typeof window.Android.isDesktopMode==='function')return window.Android.isDesktopMode();" +
			"var s=localStorage.getItem('ag_desktop_mode');return s===null?!0:s==='true'}catch(_){return !0}});" +
			"var onDesktopToggle=(0,I.useCallback)(v=>{" +
			"setIsDesktop(v);try{localStorage.setItem('ag_desktop_mode',String(v));" +
			"if(window.Android&&typeof window.Android.setDesktopMode==='function')window.Android.setDesktopMode(window.__AG_NATIVE_BRIDGE_TOKEN__||'',v)}catch(_){}},[]);" +
			v243HookTarget
		injectedTheme := v243ThemeTarget +
			`,I.createElement("div",{id:"appearance-desktop-mode",className:"w-full"},` +
			`I.createElement(xW,{label:"Desktop Mode",description:"Use desktop viewport and user agent for the workspace",rightElement:I.createElement(MW,{checked:isDesktop,onCheckedChange:onDesktopToggle})}))`
		content = strings.Replace(content, v243HookTarget, injectedHook, 1)
		content = strings.Replace(content, v243ThemeTarget, injectedTheme, 1)
		fmt.Println("[web-patch] Successfully patched Desktop Mode into Appearance (v2.43.0 react=I, row=xW/MW)")
		return content, true
	}

	v242HookTarget := `P=g!==3;var Q=g!==2,R=chrome.i18n.getMessage("8886642965462916654"),`
	v242ThemeTarget := `a(mj.THEME_MODE)&&H.createElement("div",{ref:b},H.createElement(fqd,{label:S,value:g,options:f,resolveOptionToDescription:f6e,resolveOptionToIconName:g6e,onSelect:m}))`
	if strings.Contains(content, v242HookTarget) && strings.Contains(content, v242ThemeTarget) {
		injectedHook := "var [isDesktop,setIsDesktop]=(0,H.useState)(()=>{" +
			"try{if(window.Android&&typeof window.Android.isDesktopMode==='function')return window.Android.isDesktopMode();" +
			"var s=localStorage.getItem('ag_desktop_mode');return s===null?!0:s==='true'}catch(_){return !0}});" +
			"var onDesktopToggle=(0,H.useCallback)(v=>{" +
			"setIsDesktop(v);try{localStorage.setItem('ag_desktop_mode',String(v));" +
			"if(window.Android&&typeof window.Android.setDesktopMode==='function')window.Android.setDesktopMode(window.__AG_NATIVE_BRIDGE_TOKEN__||'',v)}catch(_){}},[]);" +
			v242HookTarget
		injectedTheme := v242ThemeTarget +
			`,H.createElement("div",{id:"appearance-desktop-mode",className:"w-full"},` +
			`H.createElement(wqd,{label:"Desktop Mode",description:"Use desktop viewport and user agent for the workspace",checked:isDesktop,onCheckedChange:onDesktopToggle}))`
		content = strings.Replace(content, v242HookTarget, injectedHook, 1)
		content = strings.Replace(content, v242ThemeTarget, injectedTheme, 1)
		fmt.Println("[web-patch] Successfully patched Desktop Mode into Appearance (v2.42.0 react=H, row=wqd)")
		return content, true
	}

	v241HookTarget := `N=g!==3;var Q=g!==2,R=chrome.i18n.getMessage("8886642965462916654"),`
	v241ThemeTarget := "a(jj.THEME_MODE)&&H.createElement(\"div\",{ref:b},H.createElement(EBc,\n{label:S,value:g,options:f,resolveOptionToDescription:TPe,resolveOptionToIconName:UPe,onSelect:m}))"
	if strings.Contains(content, v241HookTarget) && strings.Contains(content, v241ThemeTarget) {
		injectedHook := "var [isDesktop,setIsDesktop]=(0,H.useState)(()=>{" +
			"try{if(window.Android&&typeof window.Android.isDesktopMode==='function')return window.Android.isDesktopMode();" +
			"var s=localStorage.getItem('ag_desktop_mode');return s===null?!0:s==='true'}catch(_){return !0}});" +
			"var onDesktopToggle=(0,H.useCallback)(v=>{" +
			"setIsDesktop(v);try{localStorage.setItem('ag_desktop_mode',String(v));" +
			"if(window.Android&&typeof window.Android.setDesktopMode==='function')window.Android.setDesktopMode(window.__AG_NATIVE_BRIDGE_TOKEN__||'',v)}catch(_){}},[]);" +
			v241HookTarget
		injectedTheme := v241ThemeTarget +
			`,H.createElement("div",{id:"appearance-desktop-mode",className:"w-full"},` +
			`H.createElement(aCc,{label:"Desktop Mode",description:"Use desktop viewport and user agent for the workspace",checked:isDesktop,onCheckedChange:onDesktopToggle}))`
		content = strings.Replace(content, v241HookTarget, injectedHook, 1)
		content = strings.Replace(content, v241ThemeTarget, injectedTheme, 1)
		fmt.Println("[web-patch] Successfully patched Desktop Mode into Appearance (v2.41.1 react=H, row=aCc)")
		return content, true
	}

	themeIdx := strings.Index(content, `{label:"Theme"`)
	var hookIdx []int
	var themeIdxMatch []int
	reactID := "D"
	winStart := 0
	var windowText string
	if themeIdx != -1 {
		winStart = themeIdx - 600
		if winStart < 0 {
			winStart = 0
		}
		winEnd := themeIdx + 500
		if winEnd > len(content) {
			winEnd = len(content)
		}
		windowText = content[winStart:winEnd]
		hookIdx = reAppearanceHookV233.FindStringSubmatchIndex(windowText)
		if hookIdx == nil {
			hookIdx = reAppearanceHookV211.FindStringSubmatchIndex(windowText)
		}
		themeIdxMatch = reAppearanceTheme.FindStringSubmatchIndex(windowText)
		if themeIdxMatch != nil {
			reactID = submatchGroup(windowText, themeIdxMatch, 1)
		}
	}

	if hookIdx == nil || themeIdxMatch == nil {
		fmt.Fprintf(os.Stderr, "[web-patch] appearance patterns not matched: hook=%v, theme=%v\n", hookIdx != nil, themeIdxMatch != nil)
		return content, false
	}

	origHook := submatchGroup(windowText, hookIdx, 1)
	injectedHook := fmt.Sprintf("var [isDesktop,setIsDesktop]=(0,%s.useState)(()=>{", reactID) +
		"try{if(window.Android&&typeof window.Android.isDesktopMode==='function')return window.Android.isDesktopMode();" +
		"var s=localStorage.getItem('ag_desktop_mode');return s===null?!0:s==='true'}catch(_){return !0}});" +
		fmt.Sprintf("var onDesktopToggle=(0,%s.useCallback)(v=>{", reactID) +
		"setIsDesktop(v);try{localStorage.setItem('ag_desktop_mode',String(v));" +
		"if(window.Android&&typeof window.Android.setDesktopMode==='function')window.Android.setDesktopMode(window.__AG_NATIVE_BRIDGE_TOKEN__||'',v)}catch(_){}},[]);" +
		origHook

	itemComp := "bT"
	switchComp := "eT"
	if strings.Contains(content, "rightElement:") {
		for _, m := range reRightElement.FindAllStringIndex(content, -1) {
			rs := m[0] - 180
			if rs < 0 {
				rs = 0
			}
			reEnd := m[0] + 180
			if reEnd > len(content) {
				reEnd = len(content)
			}
			if sw := reSwitchPair.FindStringSubmatch(content[rs:reEnd]); sw != nil {
				itemComp = sw[2]
				switchComp = sw[3]
				break
			}
		}
	}

	origTheme := windowText[themeIdxMatch[0]:themeIdxMatch[1]]
	injectedTheme := origTheme +
		fmt.Sprintf(`,%s.createElement(%s,{label:"Desktop Mode",description:"Use desktop viewport and user agent for the workspace",`, reactID, itemComp) +
		fmt.Sprintf(`rightElement:%s.createElement(%s,{checked:isDesktop,onCheckedChange:onDesktopToggle})})`, reactID, switchComp)

	hookAbsStart := winStart + hookIdx[2]
	hookAbsEnd := winStart + hookIdx[3]
	content = content[:hookAbsStart] + injectedHook + content[hookAbsEnd:]
	content = strings.Replace(content, origTheme, injectedTheme, 1)
	fmt.Printf("[web-patch] Successfully patched Desktop Mode into Appearance (react=%s, item=%s, switch=%s)\n", reactID, itemComp, switchComp)
	return content, true
}

// PatchTouchHapticsSetting renders the persisted Touch Vibration toggle natively
// inside React's Settings -> General (Vyd) before Advanced, matching upstream
// F1/D1/wqd components with zero delayed pop-in.
func PatchTouchHapticsSetting(content string) (string, bool) {
	if strings.Contains(content, "__agTouchHapticsSettingPatch") {
		fmt.Println("[web-patch] Native Touch Vibration setting already present in main.js")
		return content, false
	}

	// v2.43.1 unified Settings -> General (hXc)
	v2431HookTarget := `var x=!!d.get("settings")?.collapseAdvancedGeneralSettings;d=l(ij.PROJECT_4K_MODE);`
	v2431JsxTarget := "g&&I.createElement(g,null),k&&I.createElement(k,null),I.createElement($Wc,"
	if strings.Contains(content, v2431HookTarget) && strings.Contains(content, v2431JsxTarget) {
		hookRepl := `/*__agTouchHapticsSettingPatch*/` +
			`var [_agHapticsOn,_setAgHapticsOn]=(0,I.useState)(()=>{try{if(typeof window.__agTouchHapticsEnabled==="function")return !!window.__agTouchHapticsEnabled();var s=localStorage.getItem("paragrav.touchVibrationEnabled");return s===null?!0:(s!=="false"&&s!=="0")}catch(_){return !0}});` +
			`(0,I.useEffect)(()=>{var h=ev=>{try{if(ev&&ev.detail&&typeof ev.detail.enabled==="boolean"){_setAgHapticsOn(ev.detail.enabled);return}if(typeof window.__agTouchHapticsEnabled==="function")_setAgHapticsOn(!!window.__agTouchHapticsEnabled())}catch(_){}};window.addEventListener("ag-touch-haptics-changed",h);return()=>{window.removeEventListener("ag-touch-haptics-changed",h)}},[]);` +
			`var _onAgHapticsToggle=(0,I.useCallback)(v=>{_setAgHapticsOn(!!v);try{if(typeof window.__agSetTouchHapticsEnabled==="function"){window.__agSetTouchHapticsEnabled(!!v,{pulse:!0})}else{localStorage.setItem("paragrav.touchVibrationEnabled",v?"true":"false")}}catch(_){}},[]);` +
			`var _agHapticsSection=I.createElement(xW,{title:"Touch & Haptics",id:"touch-haptics"},I.createElement(vW,null,I.createElement("div",{id:"agy-touch-vibration-row","data-agy-haptics-setting":"1","data-testid":"touch-vibration-setting-row",className:"w-full"},I.createElement(wW,{label:"Touch Vibration",description:"Vibrate lightly when tapping buttons, menus, and gestures",rightElement:I.createElement(LW,{checked:_agHapticsOn,onCheckedChange:_onAgHapticsToggle})}))));` +
			v2431HookTarget
		jsxRepl := "g&&I.createElement(g,null),k&&I.createElement(k,null),_agHapticsSection,I.createElement($Wc,"
		content = strings.Replace(content, v2431HookTarget, hookRepl, 1)
		content = strings.Replace(content, v2431JsxTarget, jsxRepl, 1)
		fmt.Println("[web-patch] Successfully patched Touch Vibration natively into Settings -> General (v2.43.1 hXc)")
		return content, true
	}

	// v2.43.0 unified Settings -> General (hXc)
	v243HookTarget := `var x=!!d.get("settings")?.collapseAdvancedGeneralSettings;d=l(ij.PROJECT_4K_MODE);`
	v243JsxTarget := "g&&I.createElement(g,null),k&&I.createElement(k,null),I.createElement(YWc,"
	if strings.Contains(content, v243HookTarget) && strings.Contains(content, v243JsxTarget) {
		hookRepl := `/*__agTouchHapticsSettingPatch*/` +
			`var [_agHapticsOn,_setAgHapticsOn]=(0,I.useState)(()=>{try{if(typeof window.__agTouchHapticsEnabled==="function")return !!window.__agTouchHapticsEnabled();var s=localStorage.getItem("paragrav.touchVibrationEnabled");return s===null?!0:(s!=="false"&&s!=="0")}catch(_){return !0}});` +
			`(0,I.useEffect)(()=>{var h=ev=>{try{if(ev&&ev.detail&&typeof ev.detail.enabled==="boolean"){_setAgHapticsOn(ev.detail.enabled);return}if(typeof window.__agTouchHapticsEnabled==="function")_setAgHapticsOn(!!window.__agTouchHapticsEnabled())}catch(_){}};window.addEventListener("ag-touch-haptics-changed",h);return()=>{window.removeEventListener("ag-touch-haptics-changed",h)}},[]);` +
			`var _onAgHapticsToggle=(0,I.useCallback)(v=>{_setAgHapticsOn(!!v);try{if(typeof window.__agSetTouchHapticsEnabled==="function"){window.__agSetTouchHapticsEnabled(!!v,{pulse:!0})}else{localStorage.setItem("paragrav.touchVibrationEnabled",v?"true":"false")}}catch(_){}},[]);` +
			`var _agHapticsSection=I.createElement(yW,{title:"Touch & Haptics",id:"touch-haptics"},I.createElement(wW,null,I.createElement("div",{id:"agy-touch-vibration-row","data-agy-haptics-setting":"1","data-testid":"touch-vibration-setting-row",className:"w-full"},I.createElement(xW,{label:"Touch Vibration",description:"Vibrate lightly when tapping buttons, menus, and gestures",rightElement:I.createElement(MW,{checked:_agHapticsOn,onCheckedChange:_onAgHapticsToggle})}))));` +
			v243HookTarget
		jsxRepl := "g&&I.createElement(g,null),k&&I.createElement(k,null),_agHapticsSection,I.createElement(YWc,"
		content = strings.Replace(content, v243HookTarget, hookRepl, 1)
		content = strings.Replace(content, v243JsxTarget, jsxRepl, 1)
		fmt.Println("[web-patch] Successfully patched Touch Vibration natively into Settings -> General (v2.43.0 hXc)")
		return content, true
	}

	// v2.42.0 unified Settings -> General (Vyd)
	v242HookTarget := `var z=(0,H.useRef)(null),B=(0,H.useRef)(null),D=(0,H.useCallback)(()=>{},[]),`
	v242JsxTarget := ",g&&H.createElement(g,null),k&&H.createElement(k,null),m&&\nH.createElement(uqd,"
	if strings.Contains(content, v242HookTarget) && strings.Contains(content, v242JsxTarget) {
		hookRepl := v242HookTarget +
			`_agHapticsState=null;void _agHapticsState;/*__agTouchHapticsSettingPatch*/` +
			`var [_agHapticsOn,_setAgHapticsOn]=(0,H.useState)(()=>{try{if(typeof window.__agTouchHapticsEnabled==="function")return !!window.__agTouchHapticsEnabled();var s=localStorage.getItem("paragrav.touchVibrationEnabled");return s===null?!0:(s!=="false"&&s!=="0")}catch(_){return !0}});` +
			`(0,H.useEffect)(()=>{var h=ev=>{try{if(ev&&ev.detail&&typeof ev.detail.enabled==="boolean"){_setAgHapticsOn(ev.detail.enabled);return}if(typeof window.__agTouchHapticsEnabled==="function")_setAgHapticsOn(!!window.__agTouchHapticsEnabled())}catch(_){}};window.addEventListener("ag-touch-haptics-changed",h);return()=>{window.removeEventListener("ag-touch-haptics-changed",h)}},[]);` +
			`var _onAgHapticsToggle=(0,H.useCallback)(v=>{_setAgHapticsOn(!!v);try{if(typeof window.__agSetTouchHapticsEnabled==="function"){window.__agSetTouchHapticsEnabled(!!v,{pulse:!0})}else{localStorage.setItem("paragrav.touchVibrationEnabled",v?"true":"false")}}catch(_){}},[]);` +
			`var _agHapticsSection=H.createElement(F1,{title:"Touch & Haptics",id:"touch-haptics"},H.createElement(D1,null,H.createElement("div",{id:"agy-touch-vibration-row","data-agy-haptics-setting":"1","data-testid":"touch-vibration-setting-row",className:"w-full"},H.createElement(wqd,{label:"Touch Vibration",description:"Vibrate lightly when tapping buttons, menus, and gestures",checked:_agHapticsOn,onCheckedChange:_onAgHapticsToggle}))));var `
		jsxRepl := ",g&&H.createElement(g,null),k&&H.createElement(k,null),_agHapticsSection,m&&\nH.createElement(uqd,"
		content = strings.Replace(content, v242HookTarget, hookRepl, 1)
		content = strings.Replace(content, v242JsxTarget, jsxRepl, 1)
		fmt.Println("[web-patch] Successfully patched Touch Vibration natively into Settings -> General (v2.42.0 Vyd)")
		return content, true
	}

	hookTarget := `var Y=(0,H.useRef)(null),U=(0,H.useCallback)(()=>{},[]);`
	branchETarget := `H.createElement("div",{id:"agent-permissions"},ja),H.createElement(BU,{screen:"General"}),H.createElement(hNc,{isActive:a}),H.createElement(oMc,null),f&&H.createElement(f,null),(!!na||y)&&H.createElement(IU,`
	branchNotETarget := "H.createElement(\"div\",{id:\"agent-permissions\"},la),H.createElement(BU,{screen:\"General\"}),H.createElement(hNc,{isActive:a}),H.createElement(oMc,\nnull),f&&H.createElement(f,null),y&&H.createElement(IU,"

	if !strings.Contains(content, hookTarget) || !strings.Contains(content, branchETarget) || !strings.Contains(content, branchNotETarget) {
		fmt.Fprintf(os.Stderr, "[web-patch] WARNING: Touch Vibration setting anchors not matched (hook=%v, e=%v, notE=%v)\n",
			strings.Contains(content, hookTarget),
			strings.Contains(content, branchETarget),
			strings.Contains(content, branchNotETarget),
		)
		return content, false
	}

	hookRepl := hookTarget +
		`/*__agTouchHapticsSettingPatch*/` +
		`var [_agHapticsOn,_setAgHapticsOn]=(0,H.useState)(()=>{try{if(typeof window.__agTouchHapticsEnabled==="function")return !!window.__agTouchHapticsEnabled();var s=localStorage.getItem("paragrav.touchVibrationEnabled");return s===null?!0:(s!=="false"&&s!=="0")}catch(_){return !0}});` +
		`(0,H.useEffect)(()=>{var h=ev=>{try{if(ev&&ev.detail&&typeof ev.detail.enabled==="boolean"){_setAgHapticsOn(ev.detail.enabled);return}if(typeof window.__agTouchHapticsEnabled==="function")_setAgHapticsOn(!!window.__agTouchHapticsEnabled())}catch(_){}};window.addEventListener("ag-touch-haptics-changed",h);return()=>{window.removeEventListener("ag-touch-haptics-changed",h)}},[]);` +
		`var _onAgHapticsToggle=(0,H.useCallback)(v=>{_setAgHapticsOn(!!v);try{if(typeof window.__agSetTouchHapticsEnabled==="function"){window.__agSetTouchHapticsEnabled(!!v,{pulse:!0})}else{localStorage.setItem("paragrav.touchVibrationEnabled",v?"true":"false")}}catch(_){}},[]);` +
		`var _agHapticsSection=H.createElement(dU,{title:"Touch & Haptics",id:"touch-haptics"},H.createElement(bU,null,H.createElement("div",{id:"agy-touch-vibration-row","data-agy-haptics-setting":"1","data-testid":"touch-vibration-setting-row",className:"w-full"},H.createElement(aCc,{label:"Touch Vibration",description:"Vibrate lightly when tapping buttons, menus, and gestures",checked:_agHapticsOn,onCheckedChange:_onAgHapticsToggle}))));`

	branchERepl := `H.createElement("div",{id:"agent-permissions"},ja),H.createElement(BU,{screen:"General"}),H.createElement(hNc,{isActive:a}),H.createElement(oMc,null),f&&H.createElement(f,null),_agHapticsSection,(!!na||y)&&H.createElement(IU,`
	branchNotERepl := "H.createElement(\"div\",{id:\"agent-permissions\"},la),H.createElement(BU,{screen:\"General\"}),H.createElement(hNc,{isActive:a}),H.createElement(oMc,\nnull),f&&H.createElement(f,null),_agHapticsSection,y&&H.createElement(IU,"

	content = strings.Replace(content, hookTarget, hookRepl, 1)
	content = strings.Replace(content, branchETarget, branchERepl, 1)
	content = strings.Replace(content, branchNotETarget, branchNotERepl, 1)
	fmt.Println("[web-patch] Successfully patched Touch Vibration natively into Settings -> General (qNc)")
	return content, true
}

// PatchKeepScreenOnSetting renders the persisted Keep Screen On (prevent sleep)
// toggle natively inside React's Settings -> General (Vyd) right after
// Touch & Haptics and before Advanced, matching upstream F1/D1/wqd components
// with zero delayed pop-in.
func PatchKeepScreenOnSetting(content string) (string, bool) {
	if strings.Contains(content, "__agKeepScreenOnSettingPatch") {
		fmt.Println("[web-patch] Native Keep Screen On setting already present in main.js")
		return content, false
	}

	// v2.43.1 unified Settings -> General (hXc)
	v2431HookTarget := `var x=!!d.get("settings")?.collapseAdvancedGeneralSettings;d=l(ij.PROJECT_4K_MODE);`
	if strings.Contains(content, v2431HookTarget) {
		v2431HapticsAnchor := ",_agHapticsSection,I.createElement($Wc,"
		v2431RawAnchor := "g&&I.createElement(g,null),k&&I.createElement(k,null),I.createElement($Wc,"
		hookRepl := `/*__agKeepScreenOnSettingPatch*/` +
			`var [_agKeepScreenOn,_setAgKeepScreenOn]=(0,I.useState)(()=>{try{if(typeof window.__agKeepScreenOnEnabled==="function")return !!window.__agKeepScreenOnEnabled();if(typeof window.__AG_KEEP_SCREEN_ON__==="boolean")return window.__AG_KEEP_SCREEN_ON__;var s=localStorage.getItem("paragrav.keepScreenOn");return s==="true"||s==="1"}catch(_){return !1}});` +
			`(0,I.useEffect)(()=>{var h=ev=>{try{if(ev&&ev.detail&&typeof ev.detail.enabled==="boolean"){_setAgKeepScreenOn(ev.detail.enabled);return}if(typeof window.__agKeepScreenOnEnabled==="function")_setAgKeepScreenOn(!!window.__agKeepScreenOnEnabled())}catch(_){}};window.addEventListener("ag-keep-screen-on-changed",h);return()=>{window.removeEventListener("ag-keep-screen-on-changed",h)}},[]);` +
			`var _onAgKeepScreenOnToggle=(0,I.useCallback)(v=>{_setAgKeepScreenOn(!!v);try{if(typeof window.__agSetKeepScreenOnEnabled==="function"){window.__agSetKeepScreenOnEnabled(!!v)}else{localStorage.setItem("paragrav.keepScreenOn",v?"true":"false")}}catch(_){}},[]);` +
			`var _agScreenSection=I.createElement(xW,{title:"Screen",id:"screen-keep-awake"},I.createElement(vW,null,I.createElement("div",{id:"agy-keep-screen-on-row","data-agy-keep-screen-on-setting":"1","data-testid":"keep-screen-on-setting-row",className:"w-full"},I.createElement(wW,{label:"Keep Screen On",description:"Prevent the screen from sleeping while Paragrav is open",rightElement:I.createElement(LW,{checked:_agKeepScreenOn,onCheckedChange:_onAgKeepScreenOnToggle})}))));` +
			v2431HookTarget
		switch {
		case strings.Contains(content, v2431HapticsAnchor):
			content = strings.Replace(content, v2431HookTarget, hookRepl, 1)
			content = strings.Replace(content, v2431HapticsAnchor, ",_agHapticsSection,_agScreenSection,I.createElement($Wc,", 1)
			fmt.Println("[web-patch] Successfully patched Keep Screen On natively into Settings -> General (v2.43.1 hXc)")
			return content, true
		case strings.Contains(content, v2431RawAnchor):
			content = strings.Replace(content, v2431HookTarget, hookRepl, 1)
			content = strings.Replace(content, v2431RawAnchor, "g&&I.createElement(g,null),k&&I.createElement(k,null),_agScreenSection,I.createElement($Wc,", 1)
			fmt.Println("[web-patch] Successfully patched Keep Screen On natively into Settings -> General (v2.43.1 hXc)")
			return content, true
		}
	}

	// v2.43.0 unified Settings -> General (hXc)
	v243HookTarget := `var x=!!d.get("settings")?.collapseAdvancedGeneralSettings;d=l(ij.PROJECT_4K_MODE);`
	if strings.Contains(content, v243HookTarget) {
		v243HapticsAnchor := ",_agHapticsSection,I.createElement(YWc,"
		v243RawAnchor := "g&&I.createElement(g,null),k&&I.createElement(k,null),I.createElement(YWc,"
		hookRepl := `/*__agKeepScreenOnSettingPatch*/` +
			`var [_agKeepScreenOn,_setAgKeepScreenOn]=(0,I.useState)(()=>{try{if(typeof window.__agKeepScreenOnEnabled==="function")return !!window.__agKeepScreenOnEnabled();if(typeof window.__AG_KEEP_SCREEN_ON__==="boolean")return window.__AG_KEEP_SCREEN_ON__;var s=localStorage.getItem("paragrav.keepScreenOn");return s==="true"||s==="1"}catch(_){return !1}});` +
			`(0,I.useEffect)(()=>{var h=ev=>{try{if(ev&&ev.detail&&typeof ev.detail.enabled==="boolean"){_setAgKeepScreenOn(ev.detail.enabled);return}if(typeof window.__agKeepScreenOnEnabled==="function")_setAgKeepScreenOn(!!window.__agKeepScreenOnEnabled())}catch(_){}};window.addEventListener("ag-keep-screen-on-changed",h);return()=>{window.removeEventListener("ag-keep-screen-on-changed",h)}},[]);` +
			`var _onAgKeepScreenOnToggle=(0,I.useCallback)(v=>{_setAgKeepScreenOn(!!v);try{if(typeof window.__agSetKeepScreenOnEnabled==="function"){window.__agSetKeepScreenOnEnabled(!!v)}else{localStorage.setItem("paragrav.keepScreenOn",v?"true":"false")}}catch(_){}},[]);` +
			`var _agScreenSection=I.createElement(yW,{title:"Screen",id:"screen-keep-awake"},I.createElement(wW,null,I.createElement("div",{id:"agy-keep-screen-on-row","data-agy-keep-screen-on-setting":"1","data-testid":"keep-screen-on-setting-row",className:"w-full"},I.createElement(xW,{label:"Keep Screen On",description:"Prevent the screen from sleeping while Paragrav is open",rightElement:I.createElement(MW,{checked:_agKeepScreenOn,onCheckedChange:_onAgKeepScreenOnToggle})}))));` +
			v243HookTarget
		switch {
		case strings.Contains(content, v243HapticsAnchor):
			content = strings.Replace(content, v243HookTarget, hookRepl, 1)
			content = strings.Replace(content, v243HapticsAnchor, ",_agHapticsSection,_agScreenSection,I.createElement(YWc,", 1)
			fmt.Println("[web-patch] Successfully patched Keep Screen On natively into Settings -> General (v2.43.0 hXc)")
			return content, true
		case strings.Contains(content, v243RawAnchor):
			content = strings.Replace(content, v243HookTarget, hookRepl, 1)
			content = strings.Replace(content, v243RawAnchor, "g&&I.createElement(g,null),k&&I.createElement(k,null),_agScreenSection,I.createElement(YWc,", 1)
			fmt.Println("[web-patch] Successfully patched Keep Screen On natively into Settings -> General (v2.43.0 hXc)")
			return content, true
		}
	}

	// v2.42.0 unified Settings -> General (Vyd)
	v242HookTarget := `var z=(0,H.useRef)(null),B=(0,H.useRef)(null),D=(0,H.useCallback)(()=>{},[]),`
	if strings.Contains(content, v242HookTarget) {
		v242HapticsAnchor := ",_agHapticsSection,m&&\nH.createElement(uqd,"
		v242RawAnchor := ",g&&H.createElement(g,null),k&&H.createElement(k,null),m&&\nH.createElement(uqd,"
		hookRepl := v242HookTarget +
			`_agKeepScreenState=null;void _agKeepScreenState;/*__agKeepScreenOnSettingPatch*/` +
			`var [_agKeepScreenOn,_setAgKeepScreenOn]=(0,H.useState)(()=>{try{if(typeof window.__agKeepScreenOnEnabled==="function")return !!window.__agKeepScreenOnEnabled();if(typeof window.__AG_KEEP_SCREEN_ON__==="boolean")return window.__AG_KEEP_SCREEN_ON__;var s=localStorage.getItem("paragrav.keepScreenOn");return s==="true"||s==="1"}catch(_){return !1}});` +
			`(0,H.useEffect)(()=>{var h=ev=>{try{if(ev&&ev.detail&&typeof ev.detail.enabled==="boolean"){_setAgKeepScreenOn(ev.detail.enabled);return}if(typeof window.__agKeepScreenOnEnabled==="function")_setAgKeepScreenOn(!!window.__agKeepScreenOnEnabled())}catch(_){}};window.addEventListener("ag-keep-screen-on-changed",h);return()=>{window.removeEventListener("ag-keep-screen-on-changed",h)}},[]);` +
			`var _onAgKeepScreenOnToggle=(0,H.useCallback)(v=>{_setAgKeepScreenOn(!!v);try{if(typeof window.__agSetKeepScreenOnEnabled==="function"){window.__agSetKeepScreenOnEnabled(!!v)}else{localStorage.setItem("paragrav.keepScreenOn",v?"true":"false")}}catch(_){}},[]);` +
			`var _agScreenSection=H.createElement(F1,{title:"Screen",id:"screen-keep-awake"},H.createElement(D1,null,H.createElement("div",{id:"agy-keep-screen-on-row","data-agy-keep-screen-on-setting":"1","data-testid":"keep-screen-on-setting-row",className:"w-full"},H.createElement(wqd,{label:"Keep Screen On",description:"Prevent the screen from sleeping while Paragrav is open",checked:_agKeepScreenOn,onCheckedChange:_onAgKeepScreenOnToggle}))));var `
		switch {
		case strings.Contains(content, v242HapticsAnchor):
			content = strings.Replace(content, v242HookTarget, hookRepl, 1)
			content = strings.Replace(content, v242HapticsAnchor, ",_agHapticsSection,_agScreenSection,m&&\nH.createElement(uqd,", 1)
			fmt.Println("[web-patch] Successfully patched Keep Screen On natively into Settings -> General (v2.42.0 Vyd)")
			return content, true
		case strings.Contains(content, v242RawAnchor):
			content = strings.Replace(content, v242HookTarget, hookRepl, 1)
			content = strings.Replace(content, v242RawAnchor, ",g&&H.createElement(g,null),k&&H.createElement(k,null),_agScreenSection,m&&\nH.createElement(uqd,", 1)
			fmt.Println("[web-patch] Successfully patched Keep Screen On natively into Settings -> General (v2.42.0 Vyd)")
			return content, true
		}
	}

	hookTarget := `var Y=(0,H.useRef)(null),U=(0,H.useCallback)(()=>{},[]);`
	if !strings.Contains(content, hookTarget) {
		fmt.Fprintln(os.Stderr, "[web-patch] WARNING: Keep Screen On setting hook anchor not matched")
		return content, false
	}

	hookRepl := hookTarget +
		`/*__agKeepScreenOnSettingPatch*/` +
		`var [_agKeepScreenOn,_setAgKeepScreenOn]=(0,H.useState)(()=>{try{if(typeof window.__agKeepScreenOnEnabled==="function")return !!window.__agKeepScreenOnEnabled();if(typeof window.__AG_KEEP_SCREEN_ON__==="boolean")return window.__AG_KEEP_SCREEN_ON__;var s=localStorage.getItem("paragrav.keepScreenOn");return s==="true"||s==="1"}catch(_){return !1}});` +
		`(0,H.useEffect)(()=>{var h=ev=>{try{if(ev&&ev.detail&&typeof ev.detail.enabled==="boolean"){_setAgKeepScreenOn(ev.detail.enabled);return}if(typeof window.__agKeepScreenOnEnabled==="function")_setAgKeepScreenOn(!!window.__agKeepScreenOnEnabled())}catch(_){}};window.addEventListener("ag-keep-screen-on-changed",h);return()=>{window.removeEventListener("ag-keep-screen-on-changed",h)}},[]);` +
		`var _onAgKeepScreenOnToggle=(0,H.useCallback)(v=>{_setAgKeepScreenOn(!!v);try{if(typeof window.__agSetKeepScreenOnEnabled==="function"){window.__agSetKeepScreenOnEnabled(!!v)}else{localStorage.setItem("paragrav.keepScreenOn",v?"true":"false")}}catch(_){}},[]);` +
		`var _agScreenSection=H.createElement(dU,{title:"Screen",id:"screen-keep-awake"},H.createElement(bU,null,H.createElement("div",{id:"agy-keep-screen-on-row","data-agy-keep-screen-on-setting":"1","data-testid":"keep-screen-on-setting-row",className:"w-full"},H.createElement(aCc,{label:"Keep Screen On",description:"Prevent the screen from sleeping while Paragrav is open",checked:_agKeepScreenOn,onCheckedChange:_onAgKeepScreenOnToggle}))));`

	// Prefer placing right after _agHapticsSection (standard pipeline order after PatchTouchHapticsSetting);
	// fall back to direct General layout anchors if run standalone.
	hapticsBranchE := `,_agHapticsSection,(!!na||y)&&H.createElement(IU,`
	hapticsBranchNotE := `,_agHapticsSection,y&&H.createElement(IU,`
	rawBranchE := `H.createElement("div",{id:"agent-permissions"},ja),H.createElement(BU,{screen:"General"}),H.createElement(hNc,{isActive:a}),H.createElement(oMc,null),f&&H.createElement(f,null),(!!na||y)&&H.createElement(IU,`
	rawBranchNotE := "H.createElement(\"div\",{id:\"agent-permissions\"},la),H.createElement(BU,{screen:\"General\"}),H.createElement(hNc,{isActive:a}),H.createElement(oMc,\nnull),f&&H.createElement(f,null),y&&H.createElement(IU,"

	switch {
	case strings.Contains(content, hapticsBranchE) && strings.Contains(content, hapticsBranchNotE):
		content = strings.Replace(content, hookTarget, hookRepl, 1)
		content = strings.Replace(content, hapticsBranchE, `,_agHapticsSection,_agScreenSection,(!!na||y)&&H.createElement(IU,`, 1)
		content = strings.Replace(content, hapticsBranchNotE, `,_agHapticsSection,_agScreenSection,y&&H.createElement(IU,`, 1)
	case strings.Contains(content, rawBranchE) && strings.Contains(content, rawBranchNotE):
		content = strings.Replace(content, hookTarget, hookRepl, 1)
		content = strings.Replace(content, rawBranchE, `H.createElement("div",{id:"agent-permissions"},ja),H.createElement(BU,{screen:"General"}),H.createElement(hNc,{isActive:a}),H.createElement(oMc,null),f&&H.createElement(f,null),_agScreenSection,(!!na||y)&&H.createElement(IU,`, 1)
		content = strings.Replace(content, rawBranchNotE, "H.createElement(\"div\",{id:\"agent-permissions\"},la),H.createElement(BU,{screen:\"General\"}),H.createElement(hNc,{isActive:a}),H.createElement(oMc,\nnull),f&&H.createElement(f,null),_agScreenSection,y&&H.createElement(IU,", 1)
	default:
		fmt.Fprintln(os.Stderr, "[web-patch] WARNING: Keep Screen On setting branch anchors not matched")
		return content, false
	}

	fmt.Println("[web-patch] Successfully patched Keep Screen On natively into Settings -> General (qNc)")
	return content, true
}

// PatchVoiceInput (2/26) patches default experiment flags and Android Voice-to-Text (__agVoiceBridge) hooks.
func PatchVoiceInput(content string) (string, bool) {
	if strings.Contains(content, "__agVoiceBridge") {
		fmt.Println("[web-patch] Android Voice-to-Text (__agVoiceBridge) already present in main.js")
		return content, false
	}

	modified := false

	if expAnc := strings.Index(content, "this.experimentEnabledProviders.set("); expAnc != -1 {
		expWs := maxInt(0, expAnc-220)
		expWe := minInt(len(content), expAnc+80)
		expWin := content[expWs:expWe]
		if m := reVoiceExpV239.FindStringSubmatchIndex(expWin); m != nil {
			varID := submatchGroup(expWin, m, 1)
			fnID := submatchGroup(expWin, m, 2)
			argID := submatchGroup(expWin, m, 3)
			keyID := submatchGroup(expWin, m, 4)
			repl := fmt.Sprintf(
				`%s||(%s=%s(this.stateProvider,%s=>(%s=%s[%s])?!%s.disabled:(%s==="enable-audio-transcription"||%s==="enable-remote-ai"||%s==="enable-github-decorator"||%s==="enable-voice-relay"||%s==="enable-i18n")),this.experimentEnabledProviders.set(%s,%s))`,
				varID, varID, fnID, argID, argID, argID, keyID, argID, keyID, keyID, keyID, keyID, keyID, keyID, varID,
			)
			content = content[:expWs+m[0]] + repl + content[expWs+m[1]:]
			modified = true
		}
	} else if expAnc2 := strings.Index(content, "a.experimentEnabledProviders.set("); expAnc2 != -1 {
		expWs := maxInt(0, expAnc2-220)
		expWe := minInt(len(content), expAnc2+80)
		expWin := content[expWs:expWe]
		if m := reVoiceExpOld.FindStringSubmatchIndex(expWin); m != nil {
			fnID := submatchGroup(expWin, m, 1)
			argID := submatchGroup(expWin, m, 2)
			repl := fmt.Sprintf(
				`c||(c=%s(a.stateProvider,%s=>(%s=%s[b])?!%s.disabled:(b==="enable-audio-transcription"||b==="enable-remote-ai"||b==="enable-github-decorator"||b==="enable-voice-relay"||b==="enable-i18n")),a.experimentEnabledProviders.set(b,c))`,
				fnID, argID, argID, argID, argID,
			)
			content = content[:expWs+m[0]] + repl + content[expWs+m[1]:]
			modified = true
		}
	}

	if micAnc := strings.Index(content, "Error checking microphone availability:"); micAnc != -1 {
		micWs := maxInt(0, micAnc-260)
		micWe := minInt(len(content), micAnc+260)
		micWin := content[micWs:micWe]
		if m := reVoiceMicV241.FindStringSubmatchIndex(micWin); m != nil {
			micDecl := submatchGroup(micWin, m, 1)
			pVar := submatchGroup(micWin, m, 2)
			micMid := submatchGroup(micWin, m, 5)
			repl := fmt.Sprintf(
				`%sg(%s||!!window.__agVoiceBridge?.hasMicrophone?.())%sreturn a&&((c&&(d===void 0||f))||!!window.__agVoiceBridge?.hasMicrophone?.())};`,
				micDecl, pVar, micMid,
			)
			content = content[:micWs+m[0]] + repl + content[micWs+m[1]:]
			modified = true
		} else if m := reVoiceMicV239.FindStringSubmatchIndex(micWin); m != nil {
			micDecl := submatchGroup(micWin, m, 1)
			pVar := submatchGroup(micWin, m, 2)
			micMid := submatchGroup(micWin, m, 5)
			repl := fmt.Sprintf(
				`%sb(%s||!!window.__agVoiceBridge?.hasMicrophone?.())%sreturn c&&((f&&(!g||a))||!!window.__agVoiceBridge?.hasMicrophone?.())};`,
				micDecl, pVar, micMid,
			)
			content = content[:micWs+m[0]] + repl + content[micWs+m[1]:]
			modified = true
		}
	} else {
		micOrig := `var h=g(await f(navigator.mediaDevices.enumerateDevices())).some(k=>k.kind==="audioinput");b(h)}else b(!1)`
		micRepl := `var h=g(await f(navigator.mediaDevices.enumerateDevices())).some(k=>k.kind==="audioinput");b(h||!!window.__agVoiceBridge?.hasMicrophone?.())}else b(!!window.__agVoiceBridge?.hasMicrophone?.())`
		if strings.Contains(content, micOrig) {
			content = strings.Replace(content, micOrig, micRepl, 1)
			modified = true
		}
	}

	if rpcAnc := strings.Index(content, "streamAudioTranscription:("); rpcAnc != -1 {
		rpcWs := maxInt(0, rpcAnc-20)
		rpcWe := minInt(len(content), rpcAnc+320)
		rpcWin := content[rpcWs:rpcWe]
		if m := reVoiceRPCV233.FindStringSubmatchIndex(rpcWin); m != nil {
			u1 := submatchGroup(rpcWin, m, 1)
			wrapFn := submatchGroup(rpcWin, m, 2)
			v1 := submatchGroup(rpcWin, m, 3)
			u2 := submatchGroup(rpcWin, m, 4)
			v2 := submatchGroup(rpcWin, m, 5)
			u3 := submatchGroup(rpcWin, m, 6)
			v3 := submatchGroup(rpcWin, m, 7)
			repl := fmt.Sprintf(
				`streamAudioTranscription:(...%s)=>window.__agVoiceBridge?window.__agVoiceBridge.streamAudioTranscription(%s[0],%s[1],()=>%s(%s=>%s.streamAudioTranscription(...%s))):%s(%s=>%s.streamAudioTranscription(...%s)),`+
					`sendAudioChunk:async %s=>window.__agVoiceBridge?window.__agVoiceBridge.sendAudioChunk(%s,()=>%s(async %s=>%s.sendAudioChunk(%s))):%s(async %s=>%s.sendAudioChunk(%s)),`+
					`endAudioSession:async %s=>window.__agVoiceBridge?window.__agVoiceBridge.endAudioSession(%s,()=>%s(async %s=>%s.endAudioSession(%s))):%s(async %s=>%s.endAudioSession(%s)),`,
				u1, u1, u1, wrapFn, v1, v1, u1, wrapFn, v1, v1, u1,
				u2, u2, wrapFn, v2, v2, u2, wrapFn, v2, v2, u2,
				u3, u3, wrapFn, v3, v3, u3, wrapFn, v3, v3, u3,
			)
			content = content[:rpcWs+m[0]] + repl + content[rpcWs+m[1]:]
			modified = true
		}
	}

	if ctrlAnc := strings.Index(content, "autoGainControl:!1"); ctrlAnc != -1 {
		ctrlWs := maxInt(0, ctrlAnc-140)
		ctrlWe := minInt(len(content), ctrlAnc+60)
		ctrlWin := content[ctrlWs:ctrlWe]
		if m := reVoiceMicCtrl.FindStringSubmatchIndex(ctrlWin); m != nil {
			fnHdr := submatchGroup(ctrlWin, m, 1)
			fnBody := submatchGroup(ctrlWin, m, 2)
			bypass := `if(b&&typeof b==="object"&&b.createAudioContext&&window.__agVoiceBridge?.shouldUseNativeMic?.())` +
				`return{ctx:null,stream:null,sampleRate:16E3,setDevice:()=>Promise.resolve(),reconnect:()=>Promise.resolve(),stop:()=>Promise.resolve()};`
			content = content[:ctrlWs+m[0]] + fnHdr + bypass + fnBody + content[ctrlWs+m[1]:]
			modified = true
		}
	}

	if modified {
		fmt.Println("[web-patch] Successfully patched Android Voice-to-Text (__agVoiceBridge) into main.js")
	} else {
		fmt.Fprintln(os.Stderr, "[web-patch] WARNING: voice input patterns did not match in main.js")
	}
	return content, modified
}

// PatchOnboardingLayout (3/26) patches responsive onboarding cards and non-sandboxed mobile terminal defaults.
func PatchOnboardingLayout(content string) (string, bool) {
	modified := false

	cardPairs := [][2]string{
		{
			`className:"relative border border-border bg-card rounded-2xl shadow-sm !bg-card/90 w-[480px] max-w-full max-h-[440px] overflow-y-auto [scrollbar-gutter:stable_both-edges] p-6 flex flex-col items-center gap-4 mb-4"`,
			`className:"relative border border-border bg-card rounded-2xl shadow-sm !bg-card/90 w-full max-w-[440px] box-border max-h-[440px] overflow-y-auto [scrollbar-gutter:stable_both-edges] p-6 flex flex-col items-center gap-4 mb-4"`,
		},
		{
			`className:"relative border border-border bg-card rounded-2xl shadow-sm !bg-card/90 w-[480px] max-w-full max-h-[440px] overflow-y-auto [scrollbar-gutter:stable_both-edges] p-6 flex flex-col items-stretch gap-4 mb-4"`,
			`className:"relative border border-border bg-card rounded-2xl shadow-sm !bg-card/90 w-full max-w-[440px] box-border max-h-[440px] overflow-y-auto [scrollbar-gutter:stable_both-edges] p-6 flex flex-col items-stretch gap-4 mb-4"`,
		},
		{
			`className:"w-[480px] max-w-full min-h-0 max-h-full flex flex-col overflow-hidden p-6"`,
			`className:"w-full max-w-[440px] box-border min-h-0 max-h-full flex flex-col overflow-hidden p-6"`,
		},
		{
			`className:"w-[480px] max-w-full p-6"`,
			`className:"w-full max-w-[440px] box-border p-6"`,
		},
	}
	for _, pair := range cardPairs {
		if strings.Contains(content, pair[0]) {
			content = strings.ReplaceAll(content, pair[0], pair[1])
			modified = true
		}
	}

	if reTermSandboxV240.MatchString(content) {
		content = reTermSandboxV240.ReplaceAllString(content, `${1}:!1,${2}${3}:${4}.CascadeCommandsAutoExecution.EAGER`)
		modified = true
	}
	if reTermSandbox.MatchString(content) {
		content = reTermSandbox.ReplaceAllString(content, `enableTerminalSandbox:!1,${1}cascadeAutoExecutionPolicy:${2}.CascadeCommandsAutoExecution.EAGER`)
		modified = true
	}
	if reSandboxMode.MatchString(content) {
		content = reSandboxMode.ReplaceAllString(content, `sandboxMode:!1,${1}autoExecutionPolicy:${2}.CascadeCommandsAutoExecution.EAGER`)
		modified = true
	}

	if modified {
		fmt.Println("[web-patch] Successfully patched responsive login & onboarding layout in main.js")
	} else {
		fmt.Println("[web-patch] Responsive login & onboarding layout already present in main.js")
	}
	return content, modified
}

// PatchMcpPluginsFallback (4/26) hooks MCP & Plugins RPCs with __agMcpPluginsFallback.
func PatchMcpPluginsFallback(content string) (string, bool) {
	if strings.Contains(content, "__agMcpPluginsFallback") {
		fmt.Println("[web-patch] MCP & Plugins fallback already present in main.js")
		return content, false
	}

	m := reMcpPlugins.FindStringSubmatchIndex(content)
	if m == nil {
		fmt.Fprintln(os.Stderr, "[web-patch] WARNING: MCP & Plugins RPC patterns did not match in main.js")
		return content, false
	}

	u1 := submatchGroup(content, m, 1)
	fn := submatchGroup(content, m, 2)
	v1 := submatchGroup(content, m, 3)
	createFn := submatchGroup(content, m, 4)
	tAvail := submatchGroup(content, m, 5)
	u2 := submatchGroup(content, m, 6)
	tBwg := submatchGroup(content, m, 7)
	u3 := submatchGroup(content, m, 8)
	v3 := submatchGroup(content, m, 9)
	w3 := submatchGroup(content, m, 10)
	tDl := submatchGroup(content, m, 11)
	u4 := submatchGroup(content, m, 12)
	v4 := submatchGroup(content, m, 13)
	w4 := submatchGroup(content, m, 14)
	tDel := submatchGroup(content, m, 15)

	repl := fmt.Sprintf(
		`getAvailableCascadePlugins:async %s=>{try{var r=await %s(%s=>%s.getAvailableCascadePlugins(%s(%s,%s)));if(r&&r.plugins&&r.plugins.length>0)return r}catch(_){}return window.__agMcpPluginsFallback?window.__agMcpPluginsFallback.getAvailableCascadePlugins(%s):{plugins:[]}},`+
			`getBuildWithGooglePlugins:async()=>{try{var r=await %s(%s=>%s.getBuildWithGooglePlugins(%s(%s,{})));if(r&&r.plugins&&r.plugins.length>0)return r}catch(_){}return window.__agMcpPluginsFallback?window.__agMcpPluginsFallback.getBuildWithGooglePlugins():{plugins:[]}},`+
			`downloadBuildWithGooglePlugin:async %s=>{try{return await %s(async %s=>{var %s=%s(%s);%s.pluginId=%s.uid;return %s.downloadBuildWithGooglePlugin(%s)})}catch(e){if(window.__agMcpPluginsFallback)return window.__agMcpPluginsFallback.installPluginLocally(%s.uid);throw e}},`+
			`deletePlugin:async %s=>{try{return await %s(async %s=>{var %s=%s(%s);%s.pluginId=%s.pluginId;return %s.deletePlugin(%s)})}catch(e){if(window.__agMcpPluginsFallback)return window.__agMcpPluginsFallback.removePluginLocally(%s.pluginId);throw e}}`,
		u1, fn, v1, v1, createFn, tAvail, u1, u1,
		fn, u2, u2, createFn, tBwg,
		u3, fn, v3, w3, createFn, tDl, w3, u3, v3, w3, u3,
		u4, fn, v4, w4, createFn, tDel, w4, u4, v4, w4, u4,
	)

	content = content[:m[0]] + repl + content[m[1]:]
	fmt.Println("[web-patch] Successfully patched MCP Store & Plugins fallback into main.js")
	return content, true
}

// PatchVoiceModeWorklet (5/26) fixes Voice Mode AudioWorklet CSP failure and Android getUserMedia mic contention.
func PatchVoiceModeWorklet(content string) (string, bool) {
	if strings.Contains(content, "__agVoiceMicWorkletPatch") {
		fmt.Println("[web-patch] Voice Mode AudioWorklet & mic fallback already present in main.js")
		return content, false
	}

	modified := false

	if wAnc := strings.Index(content, `.audioWorklet.addModule("data:application/javascript;base64,"+btoa(`); wAnc != -1 {
		wStart := maxInt(0, wAnc-40)
		wEnd := minInt(len(content), wAnc+160)
		wWin := content[wStart:wEnd]
		if m := reVoiceWorklet.FindStringSubmatchIndex(wWin); m != nil {
			ctxVar := submatchGroup(wWin, m, 1)
			srcVar := submatchGroup(wWin, m, 2)
			repl := fmt.Sprintf(
				`(/*__agVoiceMicWorkletPatch*/async()=>{try{return await %s.audioWorklet.addModule("./audio_processor.js")}catch(_a){try{var _b=URL.createObjectURL(new Blob([%s],{type:"application/javascript"}));try{return await %s.audioWorklet.addModule(_b)}finally{URL.revokeObjectURL(_b)}}catch(_c){return %s.audioWorklet.addModule("data:application/javascript;base64,"+btoa(%s))}}})()`,
				ctxVar, srcVar, ctxVar, ctxVar, srcVar,
			)
			content = content[:wStart+m[0]] + repl + content[wStart+m[1]:]
			modified = true
		}
	}

	if gAnc := strings.Index(content, `return navigator.mediaDevices.getUserMedia({audio:`); gAnc != -1 {
		gStart := maxInt(0, gAnc-260)
		gEnd := minInt(len(content), gAnc+360)
		gWin := content[gStart:gEnd]
		if m := reVoiceGumV239.FindStringSubmatchIndex(gWin); m != nil {
			hdr := submatchGroup(gWin, m, 1)
			aArg := submatchGroup(gWin, m, 2)
			cArg := submatchGroup(gWin, m, 4)
			dVar := submatchGroup(gWin, m, 5)
			fVar := submatchGroup(gWin, m, 6)
			varG := submatchGroup(gWin, m, 7)
			gVar := submatchGroup(gWin, m, 8)
			hoistedErrVar := submatchGroup(gWin, m, 9)
			errNameFn := submatchGroup(gWin, m, 10)
			repl := fmt.Sprintf(
				`%stry{window.Android?.cancelVoiceRecognition?.(window.__AG_NATIVE_BRIDGE_TOKEN__||"","")}catch(_){}%svar %s;if(!%s){try{return %s(await %s(navigator.mediaDevices.getUserMedia({audio:%s})))}catch(_e1){%s();var _n1=%s(_e1);if(%s?.()||_n1==="NotAllowedError"||_n1==="SecurityError")throw _e1;%s(await %s(new Promise(_r=>{window.setTimeout(_r,150)})));if(%s?.())throw _e1;try{return %s(await %s(navigator.mediaDevices.getUserMedia({audio:{echoCancellation:!0,noiseSuppression:!0}})))}catch(_e2){%s();var _n2=%s(_e2);if(%s?.()||_n2==="NotAllowedError"||_n2==="SecurityError")throw _e2;return navigator.mediaDevices.getUserMedia({audio:!0})}}}`,
				hdr, varG, hoistedErrVar, gVar, fVar, dVar, aArg, fVar, errNameFn, cArg, fVar, dVar, cArg, fVar, dVar, fVar, errNameFn, cArg,
			)
			content = content[:gStart+m[0]] + repl + content[gStart+m[1]:]
			modified = true
		} else if m := reVoiceGumOld.FindStringSubmatchIndex(gWin); m != nil {
			hdr := submatchGroup(gWin, m, 1)
			aArg := submatchGroup(gWin, m, 2)
			cArg := submatchGroup(gWin, m, 4)
			dVar := submatchGroup(gWin, m, 5)
			fVar := submatchGroup(gWin, m, 6)
			letG := submatchGroup(gWin, m, 7)
			gVar := submatchGroup(gWin, m, 8)
			repl := fmt.Sprintf(
				`%stry{window.Android?.cancelVoiceRecognition?.(window.__AG_NATIVE_BRIDGE_TOKEN__||"","")}catch(_){}%sif(!%s){try{return %s(await %s(navigator.mediaDevices.getUserMedia({audio:%s})))}catch(_e1){%s();var _n1=_e1?.name;if(%s?.()||_n1==="NotAllowedError"||_n1==="SecurityError")throw _e1;%s(await %s(new Promise(_r=>{window.setTimeout(_r,150)})));if(%s?.())throw _e1;try{return %s(await %s(navigator.mediaDevices.getUserMedia({audio:{echoCancellation:!0,noiseSuppression:!0}})))}catch(_e2){%s();var _n2=_e2?.name;if(%s?.()||_n2==="NotAllowedError"||_n2==="SecurityError")throw _e2;return navigator.mediaDevices.getUserMedia({audio:!0})}}}`,
				hdr, letG, gVar, fVar, dVar, aArg, fVar, cArg, fVar, dVar, cArg, fVar, dVar, fVar, cArg,
			)
			content = content[:gStart+m[0]] + repl + content[gStart+m[1]:]
			modified = true
		}
	}

	if modified {
		fmt.Println("[web-patch] Successfully patched Voice Mode AudioWorklet & mic fallback into main.js")
	} else {
		fmt.Fprintln(os.Stderr, "[web-patch] WARNING: Voice Mode AudioWorklet/mic patterns did not match in main.js")
	}
	return content, modified
}

// PatchRemoteProjectsStartup (6/26) ensures remote/GitHub projects and default flags load at startup,
// and ensures sidebar Group By persistence cannot drift across Mendel/cloud/port changes.
func PatchRemoteProjectsStartup(content string) (string, bool) {
	content, gbMod := PatchGroupByPersistence(content)
	if strings.Contains(content, "__agRemoteStartupPatch") {
		fmt.Println("[web-patch] Remote projects startup patch already present in main.js")
		return content, gbMod
	}

	modified := gbMod

	if uiAnc := strings.Index(content, ".experiments["); uiAnc != -1 {
		uiStart := maxInt(0, uiAnc-80)
		uiEnd := minInt(len(content), uiAnc+80)
		uiWin := content[uiStart:uiEnd]
		if m := reRemoteUIFlag.FindStringSubmatchIndex(uiWin); m != nil {
			hdr := submatchGroup(uiWin, m, 1)
			aVar := submatchGroup(uiWin, m, 2)
			bVar := submatchGroup(uiWin, m, 3)
			repl := fmt.Sprintf(
				`%s/*__agRemoteStartupPatch*/var _x=%s.experiments[%s];return _x?!_x.disabled:(%s==="enable-audio-transcription"||%s==="enable-remote-ai"||%s==="enable-github-decorator"||%s==="enable-voice-relay"||%s==="enable-i18n")}`,
				hdr, aVar, bVar, bVar, bVar, bVar, bVar, bVar,
			)
			content = content[:uiStart+m[0]] + repl + content[uiStart+m[1]:]
			modified = true
		}
	}
	if !strings.Contains(content, "__agRemoteStartupPatch") {
		v243GetExp := "getExperimentEnabled(a){return(a=\nthis.experiments[a])?!a.disabled:!1}"
		v243GetExpRepl := `getExperimentEnabled(a){/*__agRemoteStartupPatch*/var _x=this.experiments[a];return _x?!_x.disabled:(a==="enable-audio-transcription"||a==="enable-remote-ai"||a==="enable-github-decorator"||a==="enable-voice-relay"||a==="enable-i18n")}`
		if strings.Contains(content, v243GetExp) {
			content = strings.Replace(content, v243GetExp, v243GetExpRepl, 1)
			modified = true
		}
	}

	if afAnc := strings.Index(content, ".experiments;return Object.keys("); afAnc != -1 {
		afStart := maxInt(0, afAnc-80)
		afEnd := minInt(len(content), afAnc+120)
		afWin := content[afStart:afEnd]
		if m := reRemoteAllFlags.FindStringSubmatchIndex(afWin); m != nil {
			hdr := submatchGroup(afWin, m, 1)
			bVar := submatchGroup(afWin, m, 3)
			cVar := submatchGroup(afWin, m, 4)
			repl := fmt.Sprintf(
				`%svar _k=Object.keys(%s).filter(%s=>!%s[%s]?.disabled);for(var _f of["enable-audio-transcription","enable-remote-ai","enable-github-decorator","enable-voice-relay","enable-i18n"])!%s[_f]&&!_k.includes(_f)&&_k.push(_f);return _k}`,
				hdr, bVar, cVar, bVar, cVar, bVar,
			)
			content = content[:afStart+m[0]] + repl + content[afStart+m[1]:]
			modified = true
		}
	}

	if mrAnc := strings.Index(content, "flagOverrideSync.retry()"); mrAnc != -1 {
		mrStart := maxInt(0, mrAnc-300)
		mrEnd := minInt(len(content), mrAnc+220)
		mrWin := content[mrStart:mrEnd]
		m := reMendelRetryV242.FindStringSubmatchIndex(mrWin)
		if m == nil {
			m = reMendelRetryV240.FindStringSubmatchIndex(mrWin)
		}
		if m == nil {
			m = reMendelRetryOld.FindStringSubmatchIndex(mrWin)
		}
		if m != nil {
			hdr := submatchGroup(mrWin, m, 1)
			xlaFn := submatchGroup(mrWin, m, 2)
			aVar := submatchGroup(mrWin, m, 3)
			fVar := submatchGroup(mrWin, m, 4)
			tail := submatchGroup(mrWin, m, 5)
			repl := fmt.Sprintf(
				`%s;Object.keys(%s).length===0&&!%s.__agMendelRetried&&(%s.__agMendelRetried=!0,setTimeout(()=>{%s(%s)},1500),setTimeout(()=>{%s(%s)},3500))%s`,
				hdr, fVar, aVar, aVar, xlaFn, aVar, xlaFn, aVar, tail,
			)
			content = content[:mrStart+m[0]] + repl + content[mrStart+m[1]:]
			modified = true
		}
	}

	if csAnc := strings.Index(content, "projectUpdatesStream({backend:c}"); csAnc != -1 {
		csStart := maxInt(0, csAnc-120)
		csEnd := minInt(len(content), csAnc+480)
		csWin := content[csStart:csEnd]
		if m := reCloudStreamV239.FindStringSubmatchIndex(csWin); m != nil {
			hdr := submatchGroup(csWin, m, 1)
			aVar := submatchGroup(csWin, m, 2)
			bVar := submatchGroup(csWin, m, 3)
			cVar := submatchGroup(csWin, m, 4)
			fVar := submatchGroup(csWin, m, 6)
			body := submatchGroup(csWin, m, 8)
			n6Fn := submatchGroup(csWin, m, 9)
			tail := submatchGroup(csWin, m, 10)
			repl := fmt.Sprintf(
				`%s%s;if(%s===2)(async()=>{for(var _i=0;_i<5&&!%s.signal.aborted;_i++){try{var _r=await %s.lsClient.listProjects({backend:2},{signal:%s.signal});if(%s.signal.aborted)break;if(_r?.projectIds?.length>0){if(JSON.stringify(_r.projectIds)!==JSON.stringify(%s.cloudProjectIds)){%s(_r.projectIds);%s(%s)}break}}catch(_){}await new Promise(_w=>setTimeout(_w,1200))}})()%s`,
				hdr, body, cVar, bVar, aVar, bVar, bVar, aVar, fVar, n6Fn, aVar, tail,
			)
			content = content[:csStart+m[0]] + repl + content[csStart+m[1]:]
			modified = true
		}
	} else if csAnc := strings.Index(content, "projectUpdatesStream({backend:2}"); csAnc != -1 {
		csStart := maxInt(0, csAnc-120)
		csEnd := minInt(len(content), csAnc+480)
		csWin := content[csStart:csEnd]
		if m := reCloudStreamOld.FindStringSubmatchIndex(csWin); m != nil {
			hdr := submatchGroup(csWin, m, 1)
			aVar := submatchGroup(csWin, m, 2)
			bVar := submatchGroup(csWin, m, 3)
			body := submatchGroup(csWin, m, 4)
			u7Fn := submatchGroup(csWin, m, 5)
			tail := submatchGroup(csWin, m, 6)
			repl := fmt.Sprintf(
				`%s%s;(async()=>{for(var _i=0;_i<5&&!%s.signal.aborted;_i++){try{var _r=await %s.lsClient.listProjects({backend:2},{signal:%s.signal});if(%s.signal.aborted)break;if(_r?.projectIds?.length>0){if(JSON.stringify(_r.projectIds)!==JSON.stringify(%s.cloudProjectIds)){%s.cloudProjectIds=_r.projectIds;%s(%s)}break}}catch(_){}await new Promise(_w=>setTimeout(_w,1200))}})()%s`,
				hdr, body, bVar, aVar, bVar, bVar, aVar, aVar, u7Fn, aVar, tail,
			)
			content = content[:csStart+m[0]] + repl + content[csStart+m[1]:]
			modified = true
		}
	}

	if ghAnc := strings.Index(content, `("github/repo").then(`); ghAnc != -1 {
		ghStart := maxInt(0, ghAnc-40)
		ghEnd := minInt(len(content), ghAnc+220)
		ghWin := content[ghStart:ghEnd]
		if m := reGhRepo.FindStringSubmatchIndex(ghWin); m != nil {
			hdr := submatchGroup(ghWin, m, 1)
			refVar := submatchGroup(ghWin, m, 3)
			content = content[:ghStart+m[0]] + fmt.Sprintf(`%s%s.current=!1;`, hdr, refVar) + content[ghStart+m[1]:]
			modified = true
		}
	}

	if modified {
		fmt.Println("[web-patch] Successfully patched remote projects startup in main.js")
	} else {
		fmt.Fprintln(os.Stderr, "[web-patch] WARNING: remote projects startup patterns did not match in main.js")
	}
	return content, modified
}

// PatchAgentStreamResync (7/26) adds resume/visibility/stall recovery to consumeAgentStateStream
// and coordinates createAgentStateSession.requestPageUpdate with stream readiness & subscriber
// rotation so foreground resume / lock-screen unlock never fires older-message page updates
// against an aborted or unregistered subscriberId.
func PatchAgentStreamResync(content string) (string, bool) {
	hasStream := strings.Contains(content, "__agStreamResyncPatch")
	hasPage := strings.Contains(content, "__agPageUpdateResiliencePatch")
	if hasStream && hasPage {
		fmt.Println("[web-patch] Agent stream resync patch already present in main.js")
		return content, false
	}

	modified := false

	if !hasStream {
		anchor := strings.Index(content, `"[consumeAgentStateStream] streamAgentStateUpdates error:"`)
		if anchor == -1 {
			fmt.Fprintln(os.Stderr, "[web-patch] WARNING: consumeAgentStateStream anchor not found in main.js")
		} else {
			winStart := maxInt(0, anchor-2500)
			winEnd := minInt(len(content), anchor+600)
			window := content[winStart:winEnd]

			// v2.35.0+ layout (Wda/pda(a,b,c,d,f))
			streamPatched := false
			if m := reStreamResyncV235.FindStringSubmatchIndex(window); m != nil {
				hdr := submatchGroup(window, m, 1)
				aArg := submatchGroup(window, m, 2)
				bArg := submatchGroup(window, m, 3)
				dArg := submatchGroup(window, m, 5)
				fArg := submatchGroup(window, m, 6)
				gVar := submatchGroup(window, m, 7)
				hVar := submatchGroup(window, m, 8)
				aState := submatchGroup(window, m, 9)
				iVar := submatchGroup(window, m, 10)
				reqTry := submatchGroup(window, m, 11)
				jVar := submatchGroup(window, m, 12)
				lStreamVar := submatchGroup(window, m, 13)
				kFlag := submatchGroup(window, m, 14)
				forHdr := submatchGroup(window, m, 15)
				bodyToBreak := submatchGroup(window, m, 16)
				mdaFn := submatchGroup(window, m, 17)

				resetRe := regexp.MustCompile(regexp.QuoteMeta(kFlag) + `=!0,([A-Za-z0-9_$]+)=([A-Za-z0-9_$]+)=([A-Za-z0-9_$]+)=0`)
				resetStmt := ""
				netErrResetStmt := ""
				if rm := resetRe.FindStringSubmatch(bodyToBreak); rm != nil {
					resetStmt = fmt.Sprintf("%s=0;%s=0;%s=0", rm[1], rm[2], rm[3])
					netErrResetStmt = fmt.Sprintf("%s=0;", rm[1])
				}
				catchRe := regexp.MustCompile(
					`(?s)\A(.*?\})(catch\(([A-Za-z0-9_$]+)\)\{` +
						regexp.QuoteMeta(hVar) + `\(\);if\(` + regexp.QuoteMeta(dArg) + `\.signal\.aborted\)break;` +
						regexp.QuoteMeta(kFlag) + `=!0;)(.*)(if\(!` + regexp.QuoteMeta(kFlag) + `\)break\})$`,
				)
				if mc := catchRe.FindStringSubmatch(bodyToBreak); mc != nil {
					tryTail := mc[1]
					catchHdr := mc[2]
					catchBody := mc[4]
					catchTail := mc[5]
					if finIdx := strings.Index(tryTail, "}finally{"); finIdx >= 0 {
						tryTail = tryTail[:finIdx] + `;if(!_rdy){_rdy=!0;_ctl&&_ctl.setState(1)}` + tryTail[finIdx:]
					}
					setup := `/*__agStreamResyncPatch*/` +
						fmt.Sprintf(`let _ctl=%s&&%s._agCtl,_ac=new AbortController(),_rs=!1,_rdy=!1,_lm=Date.now(),`, fArg, fArg) +
						`_wh=typeof document!=="undefined"&&document.hidden,` +
						fmt.Sprintf(`_oa=()=>{_ac.abort(%s.signal.reason)},`, dArg) +
						fmt.Sprintf(`_tr=()=>{if(!_rs&&!%s.signal.aborted){_rs=!0;_ctl&&_ctl.setState(0);_ac.abort("agy_stream_resync")}},`, dArg) +
						`_ov=()=>{if(typeof document!=="undefined"){if(document.visibilityState==="hidden")_wh=!0;else if(_wh){_wh=!1;_tr()}}},` +
						`_oh=()=>{if(typeof document!=="undefined"&&document.visibilityState==="hidden"){_wh=!0;return}if(_wh||Date.now()-_lm>3E3){_wh=!1;_tr()}},` +
						fmt.Sprintf(`_isLoc=()=>{try{var _m=(typeof window!=="undefined"&&((window.__agConvModelIds&&window.__agConvModelIds[%s])||window.__agActiveModelId))||"";return typeof _m==="string"&&_m.indexOf("agy-byok::local-huggingface::")===0}catch(_){return!1}};`, bArg) +
						`_ctl&&(_ctl.setState(0),_ctl.setResync(_tr));` +
						fmt.Sprintf(`%s.signal.addEventListener("abort",_oa,{once:!0});`, dArg) +
						`if(typeof document!=="undefined")document.addEventListener("visibilitychange",_ov);` +
						`if(typeof window!=="undefined"){window.addEventListener("agy:host-resume",_oh);window.addEventListener("online",_tr)}` +
						fmt.Sprintf(`let _wd=setInterval(()=>{if(!_rs&&!%s.signal.aborted&&(%s.status===2||%s.executableStatus===2||%s.executorLoopStatus===2||%s.fullyIdle===!1)&&Date.now()-_lm>(_isLoc()?12E4:2E4))_tr()},5E3);`, dArg, aState, aState, aState, aState) +
						`try{`
					cleanup := fmt.Sprintf(`}finally{clearInterval(_wd);_ctl&&(_ctl.setState(0),_ctl.setResync(null));%s.signal.removeEventListener("abort",_oa);`, dArg) +
						`if(typeof document!=="undefined")document.removeEventListener("visibilitychange",_ov);` +
						`if(typeof window!=="undefined"){window.removeEventListener("agy:host-resume",_oh);window.removeEventListener("online",_tr)}}` +
						fmt.Sprintf(`if(!%s.signal.aborted){let _wac=new AbortController(),_woa=()=>{_wac.abort(%s.signal.reason)},_wk=()=>{if(!_rs&&!_wac.signal.aborted){%s_wac.abort("agy_stream_wake")}},_wov=()=>{if(typeof document!=="undefined"&&document.visibilityState!=="hidden")_wk()},_woh=()=>{if(typeof document==="undefined"||document.visibilityState!=="hidden")_wk()};_ctl&&_ctl.setWake(_wk);%s.signal.addEventListener("abort",_woa,{once:!0});if(typeof document!=="undefined")document.addEventListener("visibilitychange",_wov);if(typeof window!=="undefined"){window.addEventListener("agy:host-resume",_woh);window.addEventListener("online",_wk)}try{%s(await %s(%s(_rs?50:%s,_wac.signal)))}finally{_ctl&&_ctl.setWake(null);%s.signal.removeEventListener("abort",_woa);if(typeof document!=="undefined")document.removeEventListener("visibilitychange",_wov);if(typeof window!=="undefined"){window.removeEventListener("agy:host-resume",_woh);window.removeEventListener("online",_wk)}}}`,
							dArg, dArg, netErrResetStmt, dArg, hVar, gVar, mdaFn, iVar, dArg)
					elseClause := ""
					if resetStmt != "" {
						elseClause = fmt.Sprintf("else{%s}", resetStmt)
					}
					repl := hdr + setup +
						fmt.Sprintf(`%s,%s=%s(%s,{signal:_ac.signal});var %s=!1;%s_lm=Date.now();`, reqTry, lStreamVar, aArg, jVar, kFlag, forHdr) +
						fmt.Sprintf(`%s%sif(!_rs){%s}%s%s`, tryTail, catchHdr, catchBody, elseClause, catchTail) +
						cleanup
					newWindow := window[:m[0]] + repl + window[m[1]:]
					content = content[:winStart] + newWindow + content[winEnd:]
					fmt.Println("[web-patch] Successfully patched v2.35 consumeAgentStateStream (__agStreamResyncPatch)")
					modified = true
					streamPatched = true
				}
			}

			// v2.34.0 fallback (kda)
			if !streamPatched {
				m := reStreamResyncV234.FindStringSubmatchIndex(window)
				if m == nil {
					fmt.Fprintln(os.Stderr, "[web-patch] WARNING: consumeAgentStateStream pattern did not match in main.js")
				} else {
					hdr := submatchGroup(window, m, 1)
					aArg := submatchGroup(window, m, 2)
					bArg := submatchGroup(window, m, 3)
					dArg := submatchGroup(window, m, 5)
					fArg := submatchGroup(window, m, 6)
					gVar := submatchGroup(window, m, 7)
					hVar := submatchGroup(window, m, 8)
					zVar := submatchGroup(window, m, 9)
					reqTry := submatchGroup(window, m, 10)
					eVar := submatchGroup(window, m, 11)
					gStreamVar := submatchGroup(window, m, 12)
					forHdr := submatchGroup(window, m, 13)
					bodyToBreak := submatchGroup(window, m, 14)
					gFlag := submatchGroup(window, m, 15)
					timerArg := submatchGroup(window, m, 16)

					catchRe := regexp.MustCompile(
						`(?s)\A(.*?\})(catch\(([A-Za-z0-9_$]+)\)\{` +
							regexp.QuoteMeta(hVar) + `\(\);if\(` + regexp.QuoteMeta(dArg) + `\.signal\.aborted\)break;let ` +
							regexp.QuoteMeta(gFlag) + `=!0;)(.*)(if\(!` + regexp.QuoteMeta(gFlag) + `\)break\})$`,
					)
					mc := catchRe.FindStringSubmatch(bodyToBreak)
					if mc == nil {
						fmt.Fprintln(os.Stderr, "[web-patch] WARNING: consumeAgentStateStream catch block did not match in main.js")
					} else {
						tryTail := mc[1]
						catchHdr := mc[2]
						catchBody := mc[4]
						catchTail := mc[5]
						if finIdx := strings.Index(tryTail, "}finally{"); finIdx >= 0 {
							tryTail = tryTail[:finIdx] + `;if(!_rdy){_rdy=!0;_ctl&&_ctl.setState(1)}` + tryTail[finIdx:]
						}
						setup := `/*__agStreamResyncPatch*/` +
							fmt.Sprintf(`let _ctl=%s&&%s._agCtl,_ac=new AbortController(),_rs=!1,_rdy=!1,_lm=Date.now(),`, fArg, fArg) +
							`_wh=typeof document!=="undefined"&&document.hidden,` +
							fmt.Sprintf(`_oa=()=>{_ac.abort(%s.signal.reason)},`, dArg) +
							fmt.Sprintf(`_tr=()=>{if(!_rs&&!%s.signal.aborted){_rs=!0;_ctl&&_ctl.setState(0);_ac.abort("agy_stream_resync")}},`, dArg) +
							`_ov=()=>{if(typeof document!=="undefined"){if(document.visibilityState==="hidden")_wh=!0;else if(_wh){_wh=!1;_tr()}}},` +
							`_oh=()=>{if(typeof document!=="undefined"&&document.visibilityState==="hidden"){_wh=!0;return}if(_wh||Date.now()-_lm>3E3){_wh=!1;_tr()}},` +
							fmt.Sprintf(`_isLoc=()=>{try{var _m=(typeof window!=="undefined"&&((window.__agConvModelIds&&window.__agConvModelIds[%s])||window.__agActiveModelId))||"";return typeof _m==="string"&&_m.indexOf("agy-byok::local-huggingface::")===0}catch(_){return!1}};`, bArg) +
							`_ctl&&(_ctl.setState(0),_ctl.setResync(_tr));` +
							fmt.Sprintf(`%s.signal.addEventListener("abort",_oa,{once:!0});`, dArg) +
							`if(typeof document!=="undefined")document.addEventListener("visibilitychange",_ov);` +
							`if(typeof window!=="undefined"){window.addEventListener("agy:host-resume",_oh);window.addEventListener("online",_tr)}` +
							fmt.Sprintf(`let _wd=setInterval(()=>{if(!_rs&&!%s.signal.aborted&&(%s.status===2||%s.executableStatus===2||%s.executorLoopStatus===2||%s.fullyIdle===!1)&&Date.now()-_lm>(_isLoc()?12E4:2E4))_tr()},5E3);`, dArg, zVar, zVar, zVar, zVar) +
							`try{`
						cleanup := fmt.Sprintf(`}finally{clearInterval(_wd);_ctl&&(_ctl.setState(0),_ctl.setResync(null));%s.signal.removeEventListener("abort",_oa);`, dArg) +
							`if(typeof document!=="undefined")document.removeEventListener("visibilitychange",_ov);` +
							`if(typeof window!=="undefined"){window.removeEventListener("agy:host-resume",_oh);window.removeEventListener("online",_tr)}}` +
							fmt.Sprintf(`%s.signal.aborted||%s(await %s(new Promise(%s=>setTimeout(%s,_rs?50:1E3))));`, dArg, hVar, gVar, timerArg, timerArg)
						repl := hdr + setup +
							fmt.Sprintf(`%s,%s=%s(%s,{signal:_ac.signal});%s_lm=Date.now();`, reqTry, gStreamVar, aArg, eVar, forHdr) +
							fmt.Sprintf(`%s%sif(!_rs){%s}%s`, tryTail, catchHdr, catchBody, catchTail) +
							cleanup

						newWindow := window[:m[0]] + repl + window[m[1]:]
						content = content[:winStart] + newWindow + content[winEnd:]
						fmt.Println("[web-patch] Successfully patched consumeAgentStateStream (__agStreamResyncPatch) into main.js")
						modified = true
					}
				}
			}
		}
	}

	if !hasPage {
		sessAnchor := strings.Index(content, `"[createAgentStateSession] unexpected stream rejection:"`)
		if sessAnchor == -1 {
			fmt.Fprintln(os.Stderr, "[web-patch] WARNING: createAgentStateSession anchor not found in main.js")
		} else {
			winStart := maxInt(0, sessAnchor-600)
			winEnd := minInt(len(content), sessAnchor+600)
			window := content[winStart:winEnd]
			if m := reAgentStateSession.FindStringSubmatchIndex(window); m != nil {
				hdr := submatchGroup(window, m, 1)
				aArg := submatchGroup(window, m, 2)
				bArg := submatchGroup(window, m, 3)
				cArg := submatchGroup(window, m, 4)
				dArg := submatchGroup(window, m, 5)
				fVar := submatchGroup(window, m, 6)
				gVar := submatchGroup(window, m, 7)
				hVar := submatchGroup(window, m, 8)
				kVar := submatchGroup(window, m, 9)
				wdaFn := submatchGroup(window, m, 10)
				cbArg := submatchGroup(window, m, 11)
				subArg := submatchGroup(window, m, 12)
				errArg := submatchGroup(window, m, 13)
				reqArg := submatchGroup(window, m, 14)
				ecFn := submatchGroup(window, m, 15)
				schemaExpr := submatchGroup(window, m, 16)

				repl := hdr +
					`/*__agPageUpdateResiliencePatch*/` +
					fmt.Sprintf(`var _st=0,_wt=[],_trFn=null,_wkFn=null,_lastWk=0,`+
						`_setSt=_ns=>{if(_st===2&&_ns!==2)return;_st=_ns;if(_ns===1||_ns===2){var _ws=_wt.splice(0);for(var _i=0;_i<_ws.length;_i++)try{_ws[_i]()}catch(_){}}},`+
						`_waitRdy=_ms=>{if(_st===1||_st===2||%s.signal.aborted)return Promise.resolve(_st===1);return new Promise(_res=>{var _done=!1,_tm=null,_fin=()=>{if(_done)return;_done=!0;if(_tm!==null){clearTimeout(_tm);_tm=null}var _idx=_wt.indexOf(_fin);if(_idx>=0)_wt.splice(_idx,1);%s.signal.removeEventListener("abort",_fin);_res(_st===1)};_wt.push(_fin);%s.signal.addEventListener("abort",_fin,{once:!0});_tm=setTimeout(_fin,_ms)})},`+
						`_slp=(_ms,_sig)=>_sig.aborted?Promise.resolve():new Promise(_res=>{var _onA=()=>{clearTimeout(_tm);_res()},_tm=setTimeout(()=>{_sig.removeEventListener("abort",_onA);_res()},_ms);_sig.addEventListener("abort",_onA,{once:!0})}),`+
						`_ec=_e=>typeof _e==="object"&&_e!==null?("code"in _e&&typeof _e.code==="number"?_e.code:"status"in _e&&typeof _e.status==="object"&&_e.status!==null&&"getCode"in _e.status&&typeof _e.status.getCode==="function"?(_e=_e.status.getCode(),typeof _e==="number"?_e:void 0):void 0):void 0,`+
						`_ctl={setState:_setSt,setResync:_fn=>{_trFn=_fn},setWake:_fn=>{_wkFn=_fn}};`,
						kVar, kVar, kVar) +
					fmt.Sprintf(`%s(%s,%s,%s=>{%s=%s;%s.fire(%s)},%s,{...%s,_agCtl:_ctl,onSubscriberIdChanged:%s=>{%s=%s;_setSt(0);%s?.onSubscriberIdChanged?.(%s)}}).catch(%s=>{%s.signal.aborted||console.error("[createAgentStateSession] unexpected stream rejection:",String(%s))}).finally(()=>{_setSt(2)});`,
						wdaFn, aArg, cArg, cbArg, gVar, cbArg, fVar, cbArg, kVar, dArg, subArg, hVar, subArg, dArg, subArg, errArg, kVar, errArg) +
					fmt.Sprintf(`return{getState:()=>%s,onDidChange:%s.event,dispose:()=>{%s.abort("disposed");_setSt(2);%s.dispose()},requestPageUpdate:async %s=>{var _dl=Date.now()+5500,_resynced=!1,_lastErr;for(var _att=0;_att<4;_att++){if(%s.signal.aborted)throw _lastErr||Error("Session disposed");if(_st===2)throw _lastErr||Error("Agent state stream closed");if(_st!==1){var _now=Date.now();if(_wkFn&&_now-_lastWk>=800){_lastWk=_now;_wkFn()}var _rem=_dl-Date.now();if(_rem>0)await _waitRdy(Math.min(_rem,_att===0?3E3:1800))}if(%s.signal.aborted)throw _lastErr||Error("Session disposed");if(_st===2)throw _lastErr||Error("Agent state stream closed");var _sub=%s;if(!_sub){var _rem2=_dl-Date.now();if(_att>=3||_rem2<=0)throw _lastErr||Error("Agent state stream not ready");await _slp(Math.min(150,_rem2),%s.signal);continue}try{return await %s(%s(%s,{conversationId:%s,subscriberId:_sub,stepPageBounds:%s}))}catch(_err){_lastErr=_err;if(_att>=3||%s.signal.aborted||_st===2||Date.now()>=_dl)throw _err;var _code=_ec(_err),_subChanged=%s!==_sub||_st!==1,_msg=String((_err&&_err.message)||_err||"").toLowerCase(),_name=String((_err&&_err.name)||""),_staleSub=_code===5||_code===9||_code===1||/subscriber|not found/.test(_msg),_retryable=_subChanged||(_code!==3&&_code!==7&&_code!==16&&(_code===1||_code===2||_code===4||_code===5||_code===9||_code===10||_code===13||_code===14||_name==="AbortError"||_name==="TypeError"||/failed to fetch|fetch failed|network|econnreset|econnrefused|err_|socket|timeout|timed out|abort|subscriber|not found|stream|closed|eof|502|503|504/.test(_msg)));if(!_retryable)throw _err;if(!_resynced&&%s===_sub&&_st===1&&_staleSub&&_trFn){_resynced=!0;_trFn()}var _left=_dl-Date.now();if(_left<=0)throw _err;await _slp(Math.min(120*(_att+1),400,_left),%s.signal)}}throw _lastErr}}}`,
						gVar, fVar, kVar, fVar, reqArg, kVar, kVar, hVar, kVar, bArg, ecFn, schemaExpr, cArg, reqArg, kVar, hVar, hVar, kVar)

				newWindow := window[:m[0]] + repl + window[m[1]:]
				content = content[:winStart] + newWindow + content[winEnd:]
				fmt.Println("[web-patch] Successfully patched createAgentStateSession (__agPageUpdateResiliencePatch)")
				modified = true
			} else {
				fmt.Fprintln(os.Stderr, "[web-patch] WARNING: createAgentStateSession pattern did not match in main.js")
			}
		}
	}

	return content, modified
}

// PatchOlderMessagesResume prevents older-message pagination from latching a sticky
// "Couldn't load older messages · Retry" error while the page is hidden/backgrounded,
// and clears any latched error once on foreground resume (visibilitychange/agy:host-resume/online)
// while keeping pauseTopRetryOnFailure active against persistent server-down errors.
func PatchOlderMessagesResume(content string) (string, bool) {
	if strings.Contains(content, "__agOlderMessagesResumePatch") {
		fmt.Println("[web-patch] Older messages resume recovery patch already present in main.js")
		return content, false
	}

	anchor := strings.Index(content, "pauseTopRetryOnFailure:")
	if anchor == -1 {
		fmt.Fprintln(os.Stderr, "[web-patch] WARNING: older-messages pagination hook anchor not found in main.js")
		return content, false
	}

	winStart := anchor
	winEnd := minInt(len(content), anchor+15000)
	window := content[winStart:winEnd]

	mKa := reOlderTopStateSetter.FindStringSubmatchIndex(window)
	mJb := reOlderTopErrorHandler.FindStringSubmatchIndex(window)
	mVis := reOlderVisEffect.FindStringSubmatchIndex(window)
	if mKa == nil || mJb == nil || mVis == nil {
		fmt.Fprintln(os.Stderr, "[web-patch] WARNING: older-messages resume recovery patterns did not match in main.js")
		return content, false
	}

	kaFn := submatchGroup(window, mKa, 1)
	topRef := submatchGroup(window, mKa, 4)
	jbKaFn := submatchGroup(window, mJb, 6)
	if kaFn != jbKaFn {
		fmt.Fprintln(os.Stderr, "[web-patch] WARNING: older-messages state setter mismatch in main.js")
		return content, false
	}

	// Build replacement for visibilitychange useEffect first (appears after jb in window).
	hVar := submatchGroup(window, mVis, 1)
	qbVar := submatchGroup(window, mVis, 2)
	oaRef := submatchGroup(window, mVis, 3)
	mbRef := submatchGroup(window, mVis, 4)
	abRef := submatchGroup(window, mVis, 5)
	nRef := submatchGroup(window, mVis, 6)
	haRef := submatchGroup(window, mVis, 7)
	laRef := submatchGroup(window, mVis, 8)
	pbFn := submatchGroup(window, mVis, 9)

	visRepl := fmt.Sprintf(
		`(0,%s.useEffect)(()=>{if(typeof document!=="undefined"){/*__agOlderMessagesResumePatch*/var _agRec=()=>{if(typeof document!=="undefined"&&document.visibilityState==="hidden")return;if(%s.current?.phase==="error"){%s(void 0);%s.current||%s.current!==void 0||%s()}};var %s=()=>{document.visibilityState==="hidden"?(%s.current!==void 0&&(cancelAnimationFrame(%s.current),%s.current=void 0),clearTimeout(%s.current),%s.current=void 0,%s.current=%s.current):(%s.current=void 0,%s.current?.phase==="error"&&%s(void 0),%s.current||%s.current!==void 0||%s())};document.addEventListener("visibilitychange",%s);if(typeof window!=="undefined"){window.addEventListener("agy:host-resume",_agRec);window.addEventListener("online",_agRec)}return()=>{document.removeEventListener("visibilitychange",%s);if(typeof window!=="undefined"){window.removeEventListener("agy:host-resume",_agRec);window.removeEventListener("online",_agRec)}}}},[%s,%s,%s,%s,%s])`,
		hVar,
		topRef, kaFn, haRef, laRef, pbFn,
		qbVar, oaRef, oaRef, oaRef, mbRef, mbRef, abRef, nRef,
		abRef, topRef, kaFn, haRef, laRef, pbFn,
		qbVar, qbVar,
		haRef, pbFn, nRef, topRef, kaFn,
	)

	// Build replacement for jb error setter (do not latch {phase:"error"} while hidden).
	jbOrig := window[mJb[0]:mJb[1]]
	jbNeedle := kaFn + `({phase:"error"})`
	jbTarget := kaFn + `(typeof document!=="undefined"&&document.visibilityState==="hidden"?void 0:{phase:"error"})`
	if !strings.Contains(jbOrig, jbNeedle) {
		fmt.Fprintln(os.Stderr, "[web-patch] WARNING: older-messages error setter needle missing in main.js")
		return content, false
	}
	jbRepl := strings.Replace(jbOrig, jbNeedle, jbTarget, 1)

	// Apply in reverse offset order so earlier indices stay valid.
	if mVis[0] < mJb[1] {
		fmt.Fprintln(os.Stderr, "[web-patch] WARNING: unexpected older-messages pattern ordering in main.js")
		return content, false
	}
	newWindow := window[:mJb[0]] + jbRepl + window[mJb[1]:mVis[0]] + visRepl + window[mVis[1]:]
	content = content[:winStart] + newWindow + content[winEnd:]
	fmt.Println("[web-patch] Successfully patched older-messages resume recovery (__agOlderMessagesResumePatch)")
	return content, true
}

// PatchComposerPlusButton (8/26) prevents '+' Add context sheet dismissal from auto-focusing IME input.
func PatchComposerPlusButton(content string) (string, bool) {
	if strings.Contains(content, "__agComposerPlusPatch") {
		fmt.Println("[web-patch] Composer '+' IME conflict patch already present in main.js")
		return content, false
	}

	anchor := strings.Index(content, `"chat-composer-attach"`)
	if anchor == -1 {
		anchor = strings.Index(content, `"aria-label":"Add context"`)
	}
	if anchor == -1 {
		fmt.Fprintln(os.Stderr, "[web-patch] WARNING: Add context button anchor not found in main.js")
		return content, false
	}

	winStart := maxInt(0, anchor-300)
	winEnd := minInt(len(content), anchor+650)
	win := content[winStart:winEnd]

	m := reComposerPlus.FindStringSubmatchIndex(win)
	if m == nil {
		fmt.Fprintln(os.Stderr, "[web-patch] WARNING: Composer '+' finalFocus pattern did not match in main.js")
		return content, false
	}

	newWin := win[:m[0]] + submatchGroup(win, m, 1) + `/*__agComposerPlusPatch*/finalFocus:!1` + submatchGroup(win, m, 3) + win[m[1]:]
	if strings.Contains(newWin, `"aria-label":"Add context"`) &&
		!strings.Contains(newWin, `type:"button","aria-label":"Add context"`) &&
		!strings.Contains(newWin, `"type":"button","aria-label":"Add context"`) {
		newWin = strings.Replace(newWin, `"aria-label":"Add context"`, `"type":"button","aria-label":"Add context"`, 1)
	}
	content = content[:winStart] + newWin + content[winEnd:]
	fmt.Println("[web-patch] Successfully patched composer '+' menu IME conflict (__agComposerPlusPatch)")
	return content, true
}

// PatchDefaultProjectDir (9/26) defaults new project folder picker to /storage/emulated/0.
func PatchDefaultProjectDir(content string) (string, bool) {
	if strings.Contains(content, "__agDefaultProjectDirPatch") {
		fmt.Println("[web-patch] Default project directory patch already present in main.js")
		return content, false
	}

	modified := false

	if m := reDefaultProjOpen.FindStringSubmatchIndex(content); m != nil {
		prefix := submatchGroup(content, m, 1)
		kVar := submatchGroup(content, m, 5)
		sep := submatchGroup(content, m, 6)
		repl := fmt.Sprintf(`%s/*__agDefaultProjectDirPatch*/%s="/storage/emulated/0"%s`, prefix, kVar, sep)
		content = content[:m[0]] + repl + content[m[1]:]
		modified = true
	}

	if m := reDefaultProjPicker.FindStringSubmatchIndex(content); m != nil {
		hdr := submatchGroup(content, m, 1)
		reactID := submatchGroup(content, m, 2)
		fmtFn := submatchGroup(content, m, 3)
		repl := fmt.Sprintf(
			`%svar _agInit=(!b||b==="/"||/^\/data\/(data|user\/\d+)\//.test(b))?"/storage/emulated/0":b;var [k,l]=(0,%s.useState)(_agInit),[m,n]=(0,%s.useState)(%s(_agInit)),`,
			hdr, reactID, reactID, fmtFn,
		)
		content = content[:m[0]] + repl + content[m[1]:]
		modified = true
	}

	if modified {
		fmt.Println("[web-patch] Successfully patched default project directory to /storage/emulated/0 (__agDefaultProjectDirPatch)")
	} else {
		fmt.Fprintln(os.Stderr, "[web-patch] WARNING: default project directory patterns did not match in main.js")
	}
	return content, modified
}

func newFunctionBetween(content string, start, end int) bool {
	if start < 0 || end < start || end > len(content) {
		return false
	}
	return reNewFuncDecl.MatchString(content[start:end])
}

func mobileProjectSettingsSwitchAnchor(content string) (int, int) {
	markerAt := strings.Index(content, MobileProjectSettingsMarker)
	if markerAt == -1 {
		return -1, -1
	}
	loc := mobileProjectSettingsSwitchRe.FindStringIndex(content[markerAt:])
	if loc == nil {
		return -1, -1
	}
	mStart := markerAt + loc[0]
	if newFunctionBetween(content, markerAt, mStart) {
		return -1, -1
	}
	relCase := strings.Index(content[mStart:], `case "Provide Feedback":`)
	if relCase == -1 {
		return mStart, -1
	}
	return mStart, mStart + relCase
}

// PatchMobileProjectSettings (10/26) wires Project Settings screens and Projects list into mobile Settings.
func PatchMobileProjectSettings(content string) (string, bool) {
	if strings.Contains(content, "__agMobileProjectSettingsPatch") {
		fmt.Println("[web-patch] Mobile Project Settings patch already present in main.js")
		return content, false
	}

	modified := false

	mTec := reTec.FindStringSubmatchIndex(content)
	mUgc := reUgc.FindStringSubmatchIndex(content)
	if mTec != nil && mUgc != nil {
		tecHdr := submatchGroup(content, mTec, 1)
		tecBody := submatchGroup(content, mTec, 2)
		reactID := submatchGroup(content, mTec, 3)
		ugcFn := submatchGroup(content, mUgc, 1)

		tecRepl := fmt.Sprintf(
			`%s%sif(typeof a==="string"&&a.startsWith("project:"))return %s.createElement(%s,null);%s`,
			tecHdr, MobileProjectSettingsMarker, reactID, ugcFn, tecBody,
		)
		content = content[:mTec[0]] + tecRepl + content[mTec[1]:]

		markerAt := strings.Index(content, MobileProjectSettingsMarker)
		swTarget := fmt.Sprintf(`case "Provide Feedback":return %s.createElement(`, reactID)
		swAnchor := -1
		if markerAt != -1 {
			if rel := strings.Index(content[markerAt:], swTarget); rel != -1 {
				swAnchor = markerAt + rel
			}
		}
		if markerAt != -1 && swAnchor != -1 && !newFunctionBetween(content, markerAt, swAnchor) {
			content = content[:swAnchor] +
				MobileProjectSettingsCases +
				fmt.Sprintf(`return %s.createElement(%s,null);`, reactID, ugcFn) +
				content[swAnchor:]
			modified = true
		} else {
			fmt.Fprintln(os.Stderr, "[web-patch] WARNING: mobile Project Settings switch case anchor not found inside the settings screen switcher")
		}
		modified = true
	}

	// Re-locate mUgc after potential content length shift above.
	mUgc = reUgc.FindStringSubmatchIndex(content)

	xecAnchor := strings.Index(content, `isScreenVisible("Provide Feedback")`)
	var mXecHdr, mXecWs []int
	isXecV242 := false
	xecWs := 0
	xecWe := len(content)
	var xecWin string
	if xecAnchor != -1 {
		xecWs = maxInt(0, xecAnchor-200)
		xecWe = minInt(len(content), xecAnchor+2400)
		xecWin = content[xecWs:xecWe]
		mXecHdr = reXecHdrV242.FindStringSubmatchIndex(xecWin)
		if mXecHdr != nil {
			mXecWs = reXecWsV242.FindStringSubmatchIndex(xecWin)
			isXecV242 = true
		} else {
			mXecHdr = reXecHdr.FindStringSubmatchIndex(xecWin)
			mXecWs = reXecWs.FindStringSubmatchIndex(xecWin)
		}
	}

	var sgM []string
	if sgAnc := strings.Index(content, `a=>a.settingsScreen.selectedProjectId`); sgAnc != -1 {
		sgWin := content[maxInt(0, sgAnc-600):minInt(len(content), sgAnc+120)]
		sgM = reSg.FindStringSubmatch(sgWin)
	}
	var poM []string
	if mUgc != nil {
		poWin := content[mUgc[0]:minInt(len(content), mUgc[0]+600)]
		poM = rePo.FindStringSubmatch(poWin)
	}
	var uecM []string
	if uecAnc := strings.Index(content, "`settings-nav-item-${a}`"); uecAnc != -1 {
		uecWin := content[maxInt(0, uecAnc-140):minInt(len(content), uecAnc+40)]
		uecM = reUec.FindStringSubmatch(uecWin)
	}
	var lhcM []string
	if lhcAnc := strings.Index(content, `"data-testid":"settings-sidebar"`); lhcAnc != -1 {
		lhcWin := content[maxInt(0, lhcAnc-1800):lhcAnc]
		lhcM = reLhc.FindStringSubmatch(lhcWin)
	}
	var ehcM []string
	if ehcAnc := strings.Index(content, `f.project.sidecar&&d.add(f.project.id)`); ehcAnc != -1 {
		ehcWin := content[maxInt(0, ehcAnc-220):minInt(len(content), ehcAnc+60)]
		ehcM = reEhc.FindStringSubmatch(ehcWin)
	}

	if isXecV242 && mXecHdr != nil && mXecWs != nil && sgM != nil && uecM != nil && lhcM != nil && ehcM != nil {
		xecP1 := submatchGroup(xecWin, mXecHdr, 1)
		lkFn := submatchGroup(xecWin, mXecHdr, 3)
		reactID := submatchGroup(xecWin, mXecHdr, 9)
		navFn := submatchGroup(xecWin, mXecHdr, 10)
		ogFn := submatchGroup(xecWin, mXecHdr, 11)
		vSep := submatchGroup(xecWin, mXecHdr, 12)
		vecFn := submatchGroup(xecWin, mXecWs, 2)

		mgFn, pgFn, gbbFn, sgSel, tgSel := sgM[1], sgM[3], sgM[4], sgM[5], sgM[6]
		poFn, elFn := "Ln", "Il"
		if poM != nil {
			poFn, elFn = poM[2], poM[3]
		}
		uecFn := uecM[1]
		blFn, apSel, ghcFn := lhcM[1], lhcM[2], lhcM[4]
		ehcFn := ehcM[1]

		projHook := fmt.Sprintf(`var _agCtxPid=%s(%s);`, blFn, tgSel) +
			fmt.Sprintf(`var _agSelPid=%s(%s);`, blFn, sgSel) +
			`var _agPid=_agCtxPid||_agSelPid;` +
			fmt.Sprintf(`var _agHideProjs=!!%s().get("settings")?.hideProjects;`, lkFn) +
			fmt.Sprintf(`var _agApIds=%s(%s);`, blFn, apSel) +
			fmt.Sprintf(`var _agProjRaw=%s(%s().projectsStateProvider);`, elFn, poFn) +
			fmt.Sprintf(`var _agArchived=%s();`, ghcFn) +
			fmt.Sprintf(`var _agSidecars=%s();`, ehcFn) +
			fmt.Sprintf(`var [_agShowAll,_agSetShowAll]=(0,%s.useState)(!1);`, reactID) +
			fmt.Sprintf(`var _agProjMap=(0,%s.useMemo)(function(){var _m=new Map();for(var _i=0,_arr=_agProjRaw||[];_i<_arr.length;_i++){var _it=_arr[_i];if(_it&&_it.project&&_it.project.id)_m.set(_it.project.id,_it.project)}return _m},[_agProjRaw]);`, reactID) +
			fmt.Sprintf(`var _agProjs=(0,%s.useMemo)(function(){var _ids=_agApIds||[],_out=[];for(var _i=0;_i<_ids.length;_i++){var _id=_ids[_i];if(!_id||_id==="outside-of-project")continue;if(_agArchived&&_agArchived.has(_id))continue;if(_id!==_agPid&&_agSidecars&&_agSidecars.has(_id))continue;var _pr=_agProjMap.get(_id);if(_pr&&(_pr.isWorkspaceOnly||_pr.archived||(_id!==_agPid&&_pr.sidecar)))continue;_out.push({id:_id,name:(_pr&&_pr.name)||_id})}return _out},[_agApIds,_agArchived,_agSidecars,_agProjMap,_agPid]);`, reactID) +
			`var _agVisProjs=_agShowAll||_agProjs.length<=3?_agProjs:_agProjs.slice(0,3);` +
			`var _agIsProjScreen=r==="Project General"||r==="Project Folders"||r==="Project Agent";` +
			fmt.Sprintf(`(0,%s.useEffect)(function(){if(_agPid&&_agIsProjScreen){var _pk="project:"+_agPid;if(q.path[0]!==_pk)q.replace([_pk])}},[_agPid,_agIsProjScreen]);`, reactID)

		vNew := fmt.Sprintf(
			`r=q.path.length;p=r===0;var x=q.path[0]??q.exiting[0],y=x?.startsWith("workspace:"),{navigateToScreen:A}=%s(),C=()=>{t!==void 0&&c(%s(void 0));if(x&&x.startsWith("project:"))c(%s("General"));q.pop()}%s`,
			navFn, ogFn, mgFn, vSep,
		)
		projSection := fmt.Sprintf(
			`!_agHideProjs&&_agProjs.length>0&&%s.createElement(%s.Fragment,null,%s.createElement(%s,{text:"Projects"}),`+
				`_agVisProjs.map(function(it){var pid=it.id,pname=it.name;return %s.createElement(%s,{key:pid,text:"project-"+pid,label:pname,onClick:function(){c(%s(pid));c(%s({projectId:pid}));q.push("project:"+pid)}})}),`+
				`_agProjs.length>3&&%s.createElement("button",{type:"button",className:"mx-1 px-3 py-2 text-sm font-medium text-muted-foreground hover:text-foreground border-none bg-transparent text-left cursor-pointer outline-none select-none",onClick:function(){_agSetShowAll(function(s){return !s})}},_agShowAll?"Show Less":"Show All ("+_agProjs.length+")")),`,
			reactID, reactID, reactID, vecFn, reactID, uecFn, gbbFn, pgFn, reactID,
		)

		newWin := xecWin[:mXecHdr[0]] + xecP1 + projHook + vNew +
			xecWin[mXecHdr[1]:mXecWs[0]] + projSection + xecWin[mXecWs[0]:]
		content = content[:xecWs] + newWin + content[xecWe:]
		modified = true
	} else if !isXecV242 && mXecHdr != nil && mXecWs != nil && sgM != nil && poM != nil && uecM != nil && lhcM != nil && ehcM != nil {
		xecP1 := submatchGroup(xecWin, mXecHdr, 1)
		lkFn := submatchGroup(xecWin, mXecHdr, 3)
		reactID := submatchGroup(xecWin, mXecHdr, 9)
		ogFn := submatchGroup(xecWin, mXecHdr, 10)
		vSep := submatchGroup(xecWin, mXecHdr, 11)
		vecFn := submatchGroup(xecWin, mXecWs, 2)

		mgFn, pgFn, gbbFn, sgSel, tgSel := sgM[1], sgM[3], sgM[4], sgM[5], sgM[6]
		poFn, elFn := poM[2], poM[3]
		uecFn := uecM[1]
		blFn, apSel, ghcFn := lhcM[1], lhcM[2], lhcM[4]
		ehcFn := ehcM[1]

		navMid := ""
		if nm := reNavMid.FindStringSubmatch(xecWin[mXecHdr[0]:mXecHdr[1]]); nm != nil {
			navMid = nm[1]
		}

		projHook := fmt.Sprintf(`var _agCtxPid=%s(%s);`, blFn, tgSel) +
			fmt.Sprintf(`var _agSelPid=%s(%s);`, blFn, sgSel) +
			`var _agPid=_agCtxPid||_agSelPid;` +
			fmt.Sprintf(`var _agHideProjs=!!%s().get("settings")?.hideProjects;`, lkFn) +
			fmt.Sprintf(`var _agApIds=%s(%s);`, blFn, apSel) +
			fmt.Sprintf(`var _agProjRaw=%s(%s().projectsStateProvider);`, elFn, poFn) +
			fmt.Sprintf(`var _agArchived=%s();`, ghcFn) +
			fmt.Sprintf(`var _agSidecars=%s();`, ehcFn) +
			fmt.Sprintf(`var [_agShowAll,_agSetShowAll]=(0,%s.useState)(!1);`, reactID) +
			fmt.Sprintf(`var _agProjMap=(0,%s.useMemo)(function(){var _m=new Map();for(var _i=0,_arr=_agProjRaw||[];_i<_arr.length;_i++){var _it=_arr[_i];if(_it&&_it.project&&_it.project.id)_m.set(_it.project.id,_it.project)}return _m},[_agProjRaw]);`, reactID) +
			fmt.Sprintf(`var _agProjs=(0,%s.useMemo)(function(){var _ids=_agApIds||[],_out=[];for(var _i=0;_i<_ids.length;_i++){var _id=_ids[_i];if(!_id||_id==="outside-of-project")continue;if(_agArchived&&_agArchived.has(_id))continue;if(_id!==_agPid&&_agSidecars&&_agSidecars.has(_id))continue;var _pr=_agProjMap.get(_id);if(_pr&&(_pr.isWorkspaceOnly||_pr.archived||(_id!==_agPid&&_pr.sidecar)))continue;_out.push({id:_id,name:(_pr&&_pr.name)||_id})}return _out},[_agApIds,_agArchived,_agSidecars,_agProjMap,_agPid]);`, reactID) +
			`var _agVisProjs=_agShowAll||_agProjs.length<=3?_agProjs:_agProjs.slice(0,3);` +
			`var _agIsProjScreen=l==="Project General"||l==="Project Folders"||l==="Project Agent";` +
			fmt.Sprintf(`(0,%s.useEffect)(function(){if(_agPid&&_agIsProjScreen){var _pk="project:"+_agPid;if(k.path[0]!==_pk)k.replace([_pk])}},[_agPid,_agIsProjScreen]);`, reactID)

		vNew := fmt.Sprintf(
			`l=k.path.length;q=l===0;var r=k.path[0]??k.exiting[0],t=r?.startsWith("workspace:"),%sv=()=>{m!==void 0&&b(%s(void 0));if(r&&r.startsWith("project:"))b(%s("General"));k.pop()}%s`,
			navMid, ogFn, mgFn, vSep,
		)
		projSection := fmt.Sprintf(
			`!_agHideProjs&&_agProjs.length>0&&%s.createElement(%s.Fragment,null,%s.createElement(%s,{text:"Projects"}),`+
				`_agVisProjs.map(function(x){var pid=x.id,pname=x.name;return %s.createElement(%s,{key:pid,text:"project-"+pid,label:pname,onClick:function(){b(%s(pid));b(%s({projectId:pid}));k.push("project:"+pid)}})}),`+
				`_agProjs.length>3&&%s.createElement("button",{type:"button",className:"mx-1 px-3 py-2 text-sm font-medium text-muted-foreground hover:text-foreground border-none bg-transparent text-left cursor-pointer outline-none select-none",onClick:function(){_agSetShowAll(function(s){return !s})}},_agShowAll?"Show Less":"Show All ("+_agProjs.length+")")),`,
			reactID, reactID, reactID, vecFn, reactID, uecFn, gbbFn, pgFn, reactID,
		)

		newWin := xecWin[:mXecHdr[0]] + xecP1 + projHook + vNew +
			xecWin[mXecHdr[1]:mXecWs[0]] + projSection + xecWin[mXecWs[0]:]
		content = content[:xecWs] + newWin + content[xecWe:]
		modified = true
	}

	v243XecHdr := `t=r.path.length;q=t===0;var y=r.path[0]??r.exiting[0],A=y?.startsWith("workspace:"),{navigateToScreen:C}=tW(),z=()=>{u!==void 0&&d(ZE(void 0));r.pop()},B=`
	v243XecWs := `p.map(H=>I.createElement(I.Fragment,{key:H.section},I.createElement(jYc,{text:cHc(H.section)}),H.screens.map(M=>I.createElement(iYc,{key:M,text:M,label:c(M),onClick:()=>{C(M);r.push(M)}})))),`
	v2431XecHdr := `t=r.path.length;q=t===0;var y=r.path[0]??r.exiting[0],A=y?.startsWith("workspace:"),{navigateToScreen:C}=sW(),z=()=>{u!==void 0&&d(YE(void 0));r.pop()},B=`
	v2431XecWs := `p.map(H=>I.createElement(I.Fragment,{key:H.section},I.createElement(lYc,{text:fHc(H.section)}),H.screens.map(M=>I.createElement(kYc,{key:M,text:M,label:c(M),onClick:()=>{C(M);r.push(M)}})))),`
	if !strings.Contains(content, "_agPid=") && strings.Contains(content, v2431XecHdr) && strings.Contains(content, v2431XecWs) {
		projHook := `var _agCtxPid=Ll(bF);var _agSelPid=Ll(aF);var _agPid=_agCtxPid||_agSelPid;` +
			`var _agHideProjs=!!wk().get("settings")?.hideProjects;` +
			`var _agApIds=Ll(To);` +
			`var _agProjRaw=Ol(Vn().projectsStateProvider);` +
			`var _agArchived=W0c();` +
			`var _agSidecars=U0c();` +
			`var [_agShowAll,_agSetShowAll]=(0,I.useState)(!1);` +
			`var _agProjMap=(0,I.useMemo)(function(){var _m=new Map();for(var _i=0,_arr=_agProjRaw||[];_i<_arr.length;_i++){var _it=_arr[_i];if(_it&&_it.project&&_it.project.id)_m.set(_it.project.id,_it.project)}return _m},[_agProjRaw]);` +
			`var _agProjs=(0,I.useMemo)(function(){var _ids=_agApIds||[],_out=[];for(var _i=0;_i<_ids.length;_i++){var _id=_ids[_i];if(!_id||_id==="outside-of-project")continue;if(_agArchived&&_agArchived.has(_id))continue;if(_id!==_agPid&&_agSidecars&&_agSidecars.has(_id))continue;var _pr=_agProjMap.get(_id);if(_pr&&(_pr.isWorkspaceOnly||_pr.archived||(_id!==_agPid&&_pr.sidecar)))continue;_out.push({id:_id,name:(_pr&&_pr.name)||_id})}return _out},[_agApIds,_agArchived,_agSidecars,_agProjMap,_agPid]);` +
			`var _agVisProjs=_agShowAll||_agProjs.length<=3?_agProjs:_agProjs.slice(0,3);` +
			`var _agIsProjScreen=t==="Project General"||t==="Project Folders"||t==="Project Agent";` +
			`(0,I.useEffect)(function(){if(_agPid&&_agIsProjScreen){var _pk="project:"+_agPid;if(r.path[0]!==_pk)r.replace([_pk])}},[_agPid,_agIsProjScreen]);`
		vNew := `t=r.path.length;q=t===0;var y=r.path[0]??r.exiting[0],A=y?.startsWith("workspace:"),{navigateToScreen:C}=sW(),z=()=>{u!==void 0&&d(YE(void 0));if(y&&y.startsWith("project:"))d(WE("General"));r.pop()},B=`
		projSection := `!_agHideProjs&&_agProjs.length>0&&I.createElement(I.Fragment,null,I.createElement(lYc,{text:"Projects"}),` +
			`_agVisProjs.map(function(it){var pid=it.id,pname=it.name;return I.createElement(kYc,{key:pid,text:"project-"+pid,label:pname,onClick:function(){d(itb(pid));d(htb({projectId:pid}));r.push("project:"+pid)}})}),` +
			`_agProjs.length>3&&I.createElement("button",{type:"button",className:"mx-1 px-3 py-2 text-sm font-medium text-muted-foreground hover:text-foreground border-none bg-transparent text-left cursor-pointer outline-none select-none",onClick:function(){_agSetShowAll(function(s){return !s})}},_agShowAll?"Show Less":"Show All ("+_agProjs.length+")")),`
		content = strings.Replace(content, v2431XecHdr, projHook+vNew, 1)
		content = strings.Replace(content, v2431XecWs, projSection+v2431XecWs, 1)
		modified = true
	}

	if !strings.Contains(content, "_agPid=") && strings.Contains(content, v243XecHdr) && strings.Contains(content, v243XecWs) {
		projHook := `var _agCtxPid=Ml(cF);var _agSelPid=Ml(bF);var _agPid=_agCtxPid||_agSelPid;` +
			`var _agHideProjs=!!qk().get("settings")?.hideProjects;` +
			`var _agApIds=Ml(Uo);` +
			`var _agProjRaw=Pl(Wn().projectsStateProvider);` +
			`var _agArchived=U0c();` +
			`var _agSidecars=S0c();` +
			`var [_agShowAll,_agSetShowAll]=(0,I.useState)(!1);` +
			`var _agProjMap=(0,I.useMemo)(function(){var _m=new Map();for(var _i=0,_arr=_agProjRaw||[];_i<_arr.length;_i++){var _it=_arr[_i];if(_it&&_it.project&&_it.project.id)_m.set(_it.project.id,_it.project)}return _m},[_agProjRaw]);` +
			`var _agProjs=(0,I.useMemo)(function(){var _ids=_agApIds||[],_out=[];for(var _i=0;_i<_ids.length;_i++){var _id=_ids[_i];if(!_id||_id==="outside-of-project")continue;if(_agArchived&&_agArchived.has(_id))continue;if(_id!==_agPid&&_agSidecars&&_agSidecars.has(_id))continue;var _pr=_agProjMap.get(_id);if(_pr&&(_pr.isWorkspaceOnly||_pr.archived||(_id!==_agPid&&_pr.sidecar)))continue;_out.push({id:_id,name:(_pr&&_pr.name)||_id})}return _out},[_agApIds,_agArchived,_agSidecars,_agProjMap,_agPid]);` +
			`var _agVisProjs=_agShowAll||_agProjs.length<=3?_agProjs:_agProjs.slice(0,3);` +
			`var _agIsProjScreen=t==="Project General"||t==="Project Folders"||t==="Project Agent";` +
			`(0,I.useEffect)(function(){if(_agPid&&_agIsProjScreen){var _pk="project:"+_agPid;if(r.path[0]!==_pk)r.replace([_pk])}},[_agPid,_agIsProjScreen]);`
		vNew := `t=r.path.length;q=t===0;var y=r.path[0]??r.exiting[0],A=y?.startsWith("workspace:"),{navigateToScreen:C}=tW(),z=()=>{u!==void 0&&d(ZE(void 0));if(y&&y.startsWith("project:"))d(XE("General"));r.pop()},B=`
		projSection := `!_agHideProjs&&_agProjs.length>0&&I.createElement(I.Fragment,null,I.createElement(jYc,{text:"Projects"}),` +
			`_agVisProjs.map(function(it){var pid=it.id,pname=it.name;return I.createElement(iYc,{key:pid,text:"project-"+pid,label:pname,onClick:function(){d(ftb(pid));d(etb({projectId:pid}));r.push("project:"+pid)}})}),` +
			`_agProjs.length>3&&I.createElement("button",{type:"button",className:"mx-1 px-3 py-2 text-sm font-medium text-muted-foreground hover:text-foreground border-none bg-transparent text-left cursor-pointer outline-none select-none",onClick:function(){_agSetShowAll(function(s){return !s})}},_agShowAll?"Show Less":"Show All ("+_agProjs.length+")")),`
		content = strings.Replace(content, v243XecHdr, projHook+vNew, 1)
		content = strings.Replace(content, v243XecWs, projSection+v243XecWs, 1)
		modified = true
	}

	if modified {
		fmt.Println("[web-patch] Successfully patched mobile Project Settings (__agMobileProjectSettingsPatch)")
	} else {
		fmt.Fprintln(os.Stderr, "[web-patch] WARNING: mobile Project Settings patterns did not match in main.js")
	}
	return content, modified
}

// PatchRemoteAvatarSpacer (11/26) removes empty right-side avatarSpacer gap on Remote Control top bars.
func PatchRemoteAvatarSpacer(content string) (string, bool) {
	if strings.Contains(content, "__agRemoteAvatarSpacerPatch") {
		fmt.Println("[web-patch] Remote Control avatarSpacer patch already present in main.js")
		return content, false
	}

	target := `avatarSpacer:{feature:!0},browserSubagentGlicHost:`
	repl := `/*__agRemoteAvatarSpacerPatch*/avatarSpacer:{feature:!1},browserSubagentGlicHost:`
	if !strings.Contains(content, target) {
		fmt.Fprintln(os.Stderr, "[web-patch] WARNING: Remote Control avatarSpacer pattern did not match in main.js")
		return content, false
	}
	content = strings.Replace(content, target, repl, 1)
	fmt.Println("[web-patch] Successfully patched Remote Control avatarSpacer (__agRemoteAvatarSpacerPatch)")
	return content, true
}

// PatchRemoteControlBoot prevents blank white screens and Electron onboarding hijacks
// when connecting via Remote Control to Paragrav Desktop:
//  1. Disables multi-screen Electron onboarding (`screens:[2,9,7]`) in isRemoteControl
//     mode (matching ej.Web.Desktop), while preserving `/onboarding?login=true` when
//     Desktop is signed out and preventing `RLe` from returning `null` on `initialized===false`.
//  2. Ensures `Xef.subscribe()` marks `this.initialized=!0` on the initial
//     `JetboxSubscribeToStateResponse` even when both `appState` and `userConfig` are
//     empty (`{}` on fresh Paragrav Desktop installs), and unblocks `this.initialized`
//     on `onError` in Remote Control mode or when connecting to older Desktop servers
//     where `JetboxSubscribeToState` is unimplemented/not-found (codes 12 / 5).
func PatchRemoteControlBoot(content string) (string, bool) {
	if strings.Contains(content, "__agRemoteControlBootPatch") {
		fmt.Println("[web-patch] Remote Control boot & state initialization patch already present in main.js")
		return content, false
	}

	modified := false

	rcOnbTarget := `onboarding:{feature:{enabled:!0,screens:[2,9,7]}},machineSwitcher:{feature:a.instanceSelectorComponent??null}`
	rcOnbRepl := `/*__agRemoteControlBootPatch*/onboarding:{feature:{enabled:!1,screens:[]}},machineSwitcher:{feature:a.instanceSelectorComponent??null}`
	if strings.Contains(content, rcOnbTarget) {
		content = strings.Replace(content, rcOnbTarget, rcOnbRepl, 1)
		modified = true
	} else {
		fmt.Fprintln(os.Stderr, "[web-patch] WARNING: Remote Control onboarding feature pattern did not match in main.js")
	}

	xefInitTarget := `this.serverUserConfigReceived=!0;d.userConfig=a;b=!0}b&&(this.rootProvider.setState(d),this.initialized=!0,`
	xefInitRepl := `this.serverUserConfigReceived=!0;d.userConfig=a;b=!0}(b||!this.initialized)&&(this.rootProvider.setState(d),this.initialized=!0,`
	if idx := strings.Index(content, xefInitTarget); idx != -1 {
		fireProp := ""
		after := content[idx+len(xefInitTarget) : minInt(len(content), idx+len(xefInitTarget)+80)]
		if dotFire := strings.Index(after, ".fire()"); dotFire > 0 {
			cand := after[:dotFire]
			if strings.HasPrefix(cand, "this.") {
				fireProp = cand
			}
		}
		content = strings.Replace(content, xefInitTarget, xefInitRepl, 1)
		modified = true

		if fireProp != "" {
			discAnchor := `"[Settings] Failed to flush pre-hydration custom models:"`
			if dIdx := strings.Index(content, discAnchor); dIdx != -1 {
				dEnd := minInt(len(content), dIdx+260)
				dWin := content[dIdx:dEnd]
				oldDisc := `,onDisconnect:()=>{this.connectionHealthProvider.setState(!1)}})`
				if strings.Contains(dWin, oldDisc) {
					newDisc := fmt.Sprintf(
						`,onError:_agErr=>{if(!this.initialized&&(Xj()||_agErr?.code===12||_agErr?.code===5)){this.initialized=!0;%s.fire()}},onDisconnect:()=>{this.connectionHealthProvider.setState(!1)}})`,
						fireProp,
					)
					content = content[:dIdx] + strings.Replace(dWin, oldDisc, newDisc, 1) + content[dEnd:]
				}
			}
		}
	} else {
		fmt.Fprintln(os.Stderr, "[web-patch] WARNING: Xef JetboxSubscribeToState initialization pattern did not match in main.js")
	}

	if modified {
		fmt.Println("[web-patch] Successfully patched Remote Control boot & state initialization (__agRemoteControlBootPatch)")
	}
	return content, modified
}

// PatchGoogleAccountsHooks (12/26) hooks userStatus sync and quota summary for Google Accounts.
func PatchGoogleAccountsHooks(content string) (string, bool) {
	if strings.Contains(content, "__agGoogleAccountsPatch") {
		fmt.Println("[web-patch] Google Accounts quota hooks already present in main.js")
		return content, false
	}

	modified := false

	// v2.42.0 $1 userStatus sync (with minValidFetchSeq / latestAppliedSeq / onRefreshLocalModelQuota)
	usTargetV242 := `let {userStatus:B}=n(await m(k?a.getUserStatus({forceRefresh:!0}):a.getUserStatus()));if(!(f()||x<t.minValidFetchSeq||x<t.latestAppliedSeq)){if(B){`
	usTarget := `let {userStatus:q}=m(await l(k?a.getUserStatus({forceRefresh:!0}):a.getUserStatus()));if(!f()){if(q){`
	if usIdx := strings.Index(content, usTargetV242); usIdx != -1 {
		fnWin := content[maxInt(0, usIdx-550):usIdx]
		syncFn := "$1"
		if fm := reGoogleSyncFn.FindStringSubmatch(fnWin); fm != nil {
			syncFn = fm[1]
		}
		resetWin := content[usIdx:minInt(len(content), usIdx+4500)]
		resetCalls := "b.dispatch(AD.util.resetApiState());b.dispatch(mC.util.resetApiState());b.dispatch(qD.util.resetApiState());"
		if rm := reGoogleReset.FindStringSubmatch(resetWin); rm != nil {
			var b strings.Builder
			for _, g := range rm[1:] {
				if g != "" {
					fmt.Fprintf(&b, "b.dispatch(%s.util.resetApiState());", g)
				}
			}
			resetCalls = b.String()
		}
		usRepl := usTargetV242 +
			`/*__agGoogleAccountsPatch*/` +
			`try{window.__agGoogleAccounts?.patchUserStatus?.(B)}catch(_){}` +
			fmt.Sprintf(`var _agRefreshUs=()=>{try{return %s({agentService:a,store:b,geminiModelsOnly:c,onTelemetrySettingChanged:d,isDisposed:()=>!1,onStatusUnavailable:g,ifFetchFails:"keepStatus",forceRefresh:!0,onRefreshLocalModelQuota:l})}catch(_){}};`, syncFn) +
			fmt.Sprintf(`var _agHelpers={resetCaches:()=>{try{yKb(b);%s}catch(_){}}};`, resetCalls) +
			`window.__agUserStatusRefresh=()=>{try{_agHelpers.resetCaches();return _agRefreshUs()}catch(_){}};` +
			`try{window.__agGoogleAccounts?.onUserStatus?.(B,b,a,_agRefreshUs,_agHelpers)}catch(_){}`
		content = content[:usIdx] + usRepl + content[usIdx+len(usTargetV242):]
		modified = true
	} else if usIdx := strings.Index(content, usTarget); usIdx != -1 {
		fnWin := content[maxInt(0, usIdx-350):usIdx]
		syncFn := "oBc"
		if fm := reGoogleSyncFn.FindStringSubmatch(fnWin); fm != nil {
			syncFn = fm[1]
		}
		resetWin := content[usIdx:minInt(len(content), usIdx+3500)]
		resetCalls := "b.dispatch(gD.util.resetApiState());b.dispatch(aC.util.resetApiState());b.dispatch(XC.util.resetApiState());"
		if rm := reGoogleReset.FindStringSubmatch(resetWin); rm != nil {
			var b strings.Builder
			for _, g := range rm[1:] {
				if g != "" {
					fmt.Fprintf(&b, "b.dispatch(%s.util.resetApiState());", g)
				}
			}
			resetCalls = b.String()
		}
		usRepl := usTarget +
			`/*__agGoogleAccountsPatch*/` +
			`try{window.__agGoogleAccounts?.patchUserStatus?.(q)}catch(_){}` +
			fmt.Sprintf(`var _agRefreshUs=()=>{try{return %s({agentService:a,store:b,geminiModelsOnly:c,onTelemetrySettingChanged:d,isDisposed:()=>!1,onStatusUnavailable:g,ifFetchFails:"keepStatus",forceRefresh:!0})}catch(_){}};`, syncFn) +
			fmt.Sprintf(`var _agHelpers={resetCaches:()=>{try{%s}catch(_){}}};`, resetCalls) +
			`window.__agUserStatusRefresh=()=>{try{_agHelpers.resetCaches();return _agRefreshUs()}catch(_){}};` +
			`try{window.__agGoogleAccounts?.onUserStatus?.(q,b,a,_agRefreshUs,_agHelpers)}catch(_){}`
		content = content[:usIdx] + usRepl + content[usIdx+len(usTarget):]
		modified = true
	}

	pucTargetV2431 := `function NJc(){var a=Kl(),b=Jl(),c=(0,I.useContext)(dA),d=Ll(Gl),f=Od()?.core.authService,`
	pucReplV2431 := `function NJc(){var a=Kl(),b=Jl(),c=(0,I.useContext)(dA),d=Ll(Gl),f=Od()?.core.authService,` +
		`_agCc=Od()?.core.cloudCodeService;` +
		`(0,I.useEffect)(()=>{if(_agCc&&typeof _agCc.retrieveUserQuotaSummary==="function")` +
		`try{window.__agGoogleAccounts?.setQuotaFetcher?.(_agCc.retrieveUserQuotaSummary.bind(_agCc))}catch(_){}},[_agCc]);` +
		`var `
	pucTargetV243 := `function LJc(){var a=Ll(),b=Kl(),c=(0,I.useContext)(eA),d=Ml(Hl),f=Od()?.core.authService,`
	pucReplV243 := `function LJc(){var a=Ll(),b=Kl(),c=(0,I.useContext)(eA),d=Ml(Hl),f=Od()?.core.authService,` +
		`_agCc=Od()?.core.cloudCodeService;` +
		`(0,I.useEffect)(()=>{if(_agCc&&typeof _agCc.retrieveUserQuotaSummary==="function")` +
		`try{window.__agGoogleAccounts?.setQuotaFetcher?.(_agCc.retrieveUserQuotaSummary.bind(_agCc))}catch(_){}},[_agCc]);` +
		`var `
	pucTargetV242 := `function Upd(){var a=El(),b=Dl(),c=(0,H.useContext)(Iz),d=Fl(Al),f=Md()?.core.authService,`
	pucReplV242 := `function Upd(){var a=El(),b=Dl(),c=(0,H.useContext)(Iz),d=Fl(Al),f=Md()?.core.authService,` +
		`_agCc=Md()?.core.cloudCodeService;` +
		`(0,H.useEffect)(()=>{if(_agCc&&typeof _agCc.retrieveUserQuotaSummary==="function")` +
		`try{window.__agGoogleAccounts?.setQuotaFetcher?.(_agCc.retrieveUserQuotaSummary.bind(_agCc))}catch(_){}},[_agCc]);` +
		`var `
	pucTarget := `function rBc(){var a=ul(),b=tl(),c=(0,H.useContext)(Yy),d=vl(ql),f=Ld()?.core.authService,`
	pucRepl := `function rBc(){var a=ul(),b=tl(),c=(0,H.useContext)(Yy),d=vl(ql),f=Ld()?.core.authService,` +
		`_agCc=Ld()?.core.cloudCodeService;` +
		`(0,H.useEffect)(()=>{if(_agCc&&typeof _agCc.retrieveUserQuotaSummary==="function")` +
		`try{window.__agGoogleAccounts?.setQuotaFetcher?.(_agCc.retrieveUserQuotaSummary.bind(_agCc))}catch(_){}},[_agCc]);` +
		`var `
	if strings.Contains(content, pucTargetV2431) {
		content = strings.Replace(content, pucTargetV2431, pucReplV2431, 1)
		modified = true
	} else if strings.Contains(content, pucTargetV243) {
		content = strings.Replace(content, pucTargetV243, pucReplV243, 1)
		modified = true
	} else if strings.Contains(content, pucTargetV242) {
		content = strings.Replace(content, pucTargetV242, pucReplV242, 1)
		modified = true
	} else if strings.Contains(content, pucTarget) {
		content = strings.Replace(content, pucTarget, pucRepl, 1)
		modified = true
	}

	bmbTargetV2431 := `if(!a)return YD;try{let {response:h,overageInfo:k,fromBusinessAiCode:l}=g(await f(d===void 0?a(c):a(c,d)));return Tnb(h,k?.enabled,l)}`
	bmbReplV2431 := `if(!a)return YD;` +
		`if(d===void 0)try{window.__agGoogleAccounts?.setQuotaFetcher?.(a)}catch(_){}` +
		`try{let {response:h,overageInfo:k,fromBusinessAiCode:l}=g(await f(d===void 0?a(c):a(c,d)));` +
		`if(d===void 0)try{window.__agGoogleAccounts?.onQuotaSummary?.(h)}catch(_){}` +
		`return Tnb(h,k?.enabled,l)}`
	bmbTargetV243 := `if(!a)return ZD;try{let {response:h,overageInfo:k,fromBusinessAiCode:l}=g(await f(d===void 0?a(c):a(c,d)));return Qnb(h,k?.enabled,l)}`
	bmbReplV243 := `if(!a)return ZD;` +
		`if(d===void 0)try{window.__agGoogleAccounts?.setQuotaFetcher?.(a)}catch(_){}` +
		`try{let {response:h,overageInfo:k,fromBusinessAiCode:l}=g(await f(d===void 0?a(c):a(c,d)));` +
		`if(d===void 0)try{window.__agGoogleAccounts?.onQuotaSummary?.(h)}catch(_){}` +
		`return Qnb(h,k?.enabled,l)}`
	bmbTargetV242 := `if(!a)return zD;try{let {response:h,overageInfo:k,fromBusinessAiCode:l}=g(await f(d===void 0?a(c):a(c,d)));return amb(h,k?.enabled,l)}`
	bmbReplV242 := `if(!a)return zD;` +
		`if(d===void 0)try{window.__agGoogleAccounts?.setQuotaFetcher?.(a)}catch(_){}` +
		`try{let {response:h,overageInfo:k,fromBusinessAiCode:l}=g(await f(d===void 0?a(c):a(c,d)));` +
		`if(d===void 0)try{window.__agGoogleAccounts?.onQuotaSummary?.(h)}catch(_){}` +
		`return amb(h,k?.enabled,l)}`
	ifbTarget := `if(!a)return OC;try{let {response:h,overageInfo:k}=g(await f(d===void 0?a(c):a(c,d)));return clb(h,k?.enabled)}`
	ifbRepl := `if(!a)return OC;` +
		`if(d===void 0)try{window.__agGoogleAccounts?.setQuotaFetcher?.(a)}catch(_){}` +
		`try{let {response:h,overageInfo:k}=g(await f(d===void 0?a(c):a(c,d)));` +
		`if(d===void 0)try{window.__agGoogleAccounts?.onQuotaSummary?.(h)}catch(_){}` +
		`return clb(h,k?.enabled)}`
	h9aTarget := `let {response:g}=f(await d(a(c)));return{groups:g?.groups??[],description:g?.description,isInitialized:!0}`
	h9aRepl := `let {response:g}=f(await d(a(c)));try{window.__agGoogleAccounts?.onQuotaSummary?.(g)}catch(_){}return{groups:g?.groups??[],description:g?.description,isInitialized:!0}`
	if strings.Contains(content, bmbTargetV2431) {
		content = strings.Replace(content, bmbTargetV2431, bmbReplV2431, 1)
		modified = true
	} else if strings.Contains(content, bmbTargetV243) {
		content = strings.Replace(content, bmbTargetV243, bmbReplV243, 1)
		modified = true
	} else if strings.Contains(content, bmbTargetV242) {
		content = strings.Replace(content, bmbTargetV242, bmbReplV242, 1)
		modified = true
	} else if strings.Contains(content, ifbTarget) {
		content = strings.Replace(content, ifbTarget, ifbRepl, 1)
		modified = true
	} else if strings.Contains(content, h9aTarget) {
		content = strings.Replace(content, h9aTarget, h9aRepl, 1)
		modified = true
	}

	if modified && strings.Contains(content, "__agGoogleAccountsPatch") {
		fmt.Println("[web-patch] Successfully patched Google Accounts quota hooks (__agGoogleAccountsPatch)")
	} else {
		fmt.Fprintln(os.Stderr, "[web-patch] WARNING: Google Accounts quota hooks did not match in main.js")
	}
	return content, modified
}

// GroupByPersistMarker uniquely identifies the sidebar Group By persistence patch in main.js.
const GroupByPersistMarker = `/*__agGroupByPersistPatch*/`

// PatchGroupByPersistence ensures the sidebar "Group By" mode (project, repo,
// location/Environment, status, none) is durably persisted and NEVER drifts or
// resets on its own across:
//  1. Async Mendel `enable-sidebar-redesign` resolution (`pdd()` no longer flips
//     unpersisted defaults or auto-writes `"status"` when `g0()` turns true, nor
//     depends on `sidebar_collapsed_sections`).
//  2. `cloudEnabledProvider` startup (`new Ii(!1)`) / offline / auth-refresh /
//     BYOK / Local HF flickers (`fje()` and `Rhe()`/`Xge()` no longer silently
//     downgrade `"repo"` or `"location"` to `"project"` or hide those options).
//  3. Async Mendel `enable-sidebar-inbox-mode-default` rollout (`Ied()` no longer
//     auto-enables `sidebar_inbox_mode="true"` to hijack Group By to `"status"`).
//  4. Core fallback loopback port switches (`CoreLauncher` ephemeral port changing
//     origin `https://127.0.0.1:<port>/` and isolating `localStorage`): `ucd()`
//     synchronously mirrors selections with monotonic timestamps to both
//     origin `localStorage` and a host-scoped (port-independent) `127.0.0.1`
//     cookie, hydrating the newest explicit user choice on Frame 0.
func PatchGroupByPersistence(content string) (string, bool) {
	if strings.Contains(content, "__agGroupByPersistPatch") {
		fmt.Println("[web-patch] Sidebar Group By persistence patch already present in main.js")
		return content, false
	}

	modified := false

	// 1. Replace d6c (v2.42.0) or tcd/ucd (v2.41.1) with port-independent durable localStorage + cookie persistence.
	gbHelperJS := GroupByPersistMarker +
		`var _agGBValid=new Set(["project","repo","location","status","none"]),_agGBLastTs=0;` +
		`function _agGBNorm(v){if(v==="recency")return"none";if(v==="environment")return"project";return typeof v==="string"&&_agGBValid.has(v)?v:null}` +
		`function _agGBParseRec(raw){if(typeof raw!=="string"||!raw)return null;var i=raw.indexOf("|");if(i===-1){var n=_agGBNorm(raw);return n?{v:n,ts:0}:null}var n=_agGBNorm(raw.slice(0,i)),ts=Number(raw.slice(i+1));return n?{v:n,ts:Number.isFinite(ts)&&ts>0?ts:0}:null}` +
		`function _agGBReadCookie(name){try{if(typeof document==="undefined"||typeof document.cookie!=="string")return null;var pfx=name+"=",parts=document.cookie.split(";");for(var i=0;i<parts.length;i++){var p=parts[i].trim();if(p.indexOf(pfx)===0)return decodeURIComponent(p.slice(pfx.length))}}catch(_){}return null}` +
		`function _agGBWriteCookie(name,val){try{if(typeof document==="undefined")return;var sec=typeof location!=="undefined"&&location.protocol==="https:"?"; Secure":"";document.cookie=name+"="+encodeURIComponent(val)+"; path=/; max-age=315360000; SameSite=Lax"+sec}catch(_){}}` +
		`function _agGBRead(key,svc){var recKey="__pg_groupby_v1_"+key,ckKey="pg_groupby_"+key,ls=null;try{if(typeof window!=="undefined"&&window.localStorage)ls=window.localStorage}catch(_){}var lsRec=null,lsRaw=null,svcRaw=null,ckRec=null;try{lsRec=_agGBParseRec(ls&&ls.getItem(recKey))}catch(_){}try{lsRaw=_agGBNorm(ls&&ls.getItem(key))}catch(_){}try{svcRaw=_agGBNorm(svc&&typeof svc.get==="function"?svc.get(key):null)}catch(_){}try{ckRec=_agGBParseRec(_agGBReadCookie(ckKey))}catch(_){}var best=null;if(lsRec&&ckRec){best=ckRec.ts>lsRec.ts?ckRec:lsRec}else if(ckRec){best=ckRec}else if(lsRec){best=lsRec}else if(svcRaw){best={v:svcRaw,ts:0}}else if(lsRaw){best={v:lsRaw,ts:0}}if(!best)return null;if(best.ts>_agGBLastTs)_agGBLastTs=best.ts;var rec=best.v+"|"+best.ts;if(ls){try{var needLs=!lsRaw||(ckRec&&(!lsRec||ckRec.ts>lsRec.ts));if(needLs&&ls.getItem(key)!==best.v)ls.setItem(key,best.v);if(!lsRec||lsRec.v!==best.v||lsRec.ts<best.ts)ls.setItem(recKey,rec)}catch(_){}}if(!ckRec||ckRec.v!==best.v||ckRec.ts<best.ts){_agGBWriteCookie(ckKey,rec)}return best.v}` +
		`function _agGBWrite(key,val){var norm=_agGBNorm(val);if(!norm)return null;var ts=Math.max(Date.now(),_agGBLastTs+1);_agGBLastTs=ts;var recKey="__pg_groupby_v1_"+key,ckKey="pg_groupby_"+key,rec=norm+"|"+ts;try{if(typeof window!=="undefined"&&window.localStorage){window.localStorage.setItem(key,norm);window.localStorage.setItem(recKey,rec)}}catch(_){}_agGBWriteCookie(ckKey,rec);return norm}`

	shdTarget := `function shd(a,b){a=phd(a);var c=(0,I.useCallback)(d=>d==="recency"?"none":d==="environment"?"project":typeof d==="string"&&["project","repo","location","status","none"].includes(d)?d:b,[b]);return Ak(a,fhd,c,b)}`
	shdRepl := gbHelperJS +
		`function shd(a,b){a=phd(a);var s=Od()?.core.storageService,saved=_agGBRead(a,s),d0=saved??b,c=(0,I.useCallback)(d=>_agGBNorm(d)??d0,[d0]),[v,setV]=Ak(a,fhd,c,d0),vRef=(0,I.useRef)(v);vRef.current=v;(0,I.useEffect)(()=>{if(saved&&s&&_agGBNorm(s.get(a))!==saved){try{s.store(a,saved)}catch(_){}}},[a,s,saved]);var setP=(0,I.useCallback)(next=>{var nv=typeof next==="function"?next(vRef.current):next,norm=_agGBNorm(nv);if(!norm)return;vRef.current=norm;_agGBWrite(a,norm);setV(norm)},[a,setV]);return[v,setP]}`
	qhdTarget := `function qhd(a,b){a=nhd(a);var c=(0,I.useCallback)(d=>d==="recency"?"none":d==="environment"?"project":typeof d==="string"&&["project","repo","location","status","none"].includes(d)?d:b,[b]);return Bk(a,dhd,c,b)}`
	qhdRepl := gbHelperJS +
		`function qhd(a,b){a=nhd(a);var s=Od()?.core.storageService,saved=_agGBRead(a,s),d0=saved??b,c=(0,I.useCallback)(d=>_agGBNorm(d)??d0,[d0]),[v,setV]=Bk(a,dhd,c,d0),vRef=(0,I.useRef)(v);vRef.current=v;(0,I.useEffect)(()=>{if(saved&&s&&_agGBNorm(s.get(a))!==saved){try{s.store(a,saved)}catch(_){}}},[a,s,saved]);var setP=(0,I.useCallback)(next=>{var nv=typeof next==="function"?next(vRef.current):next,norm=_agGBNorm(nv);if(!norm)return;vRef.current=norm;_agGBWrite(a,norm);setV(norm)},[a,setV]);return[v,setP]}`
	d6cTarget := `function d6c(a,b){a=a6c(a);var c=(0,H.useCallback)(d=>d==="recency"?"none":d==="environment"?"project":typeof d==="string"&&["project","repo","location","status","none"].includes(d)?d:b,[b]);return uk(a,N5c,c,b)}`
	d6cRepl := gbHelperJS +
		`function d6c(a,b){a=a6c(a);var s=Md()?.core.storageService,saved=_agGBRead(a,s),d0=saved??b,c=(0,H.useCallback)(d=>_agGBNorm(d)??d0,[d0]),[v,setV]=uk(a,N5c,c,d0),vRef=(0,H.useRef)(v);vRef.current=v;(0,H.useEffect)(()=>{if(saved&&s&&_agGBNorm(s.get(a))!==saved){try{s.store(a,saved)}catch(_){}}},[a,s,saved]);var setP=(0,H.useCallback)(next=>{var nv=typeof next==="function"?next(vRef.current):next,norm=_agGBNorm(nv);if(!norm)return;vRef.current=norm;_agGBWrite(a,norm);setV(norm)},[a,setV]);return[v,setP]}`
	ucdTarget := `function tcd(a){return a?"projectsGroupByInternal":"projectsGroupBy"}function ucd(a,b){a=tcd(a);var c=(0,H.useCallback)(d=>d==="recency"?"none":d==="environment"?"project":typeof d==="string"&&["project","repo","location","status","none"].includes(d)?d:b,[b]);return tk(a,fcd,c,b)}`
	ucdRepl := gbHelperJS +
		`function tcd(a){return a?"projectsGroupByInternal":"projectsGroupBy"}` +
		`function ucd(a,b){a=tcd(a);var s=Ld()?.core.storageService,saved=_agGBRead(a,s),d0=saved??b,c=(0,H.useCallback)(d=>_agGBNorm(d)??d0,[d0]),[v,setV]=tk(a,fcd,c,d0),vRef=(0,H.useRef)(v);vRef.current=v;(0,H.useEffect)(()=>{if(saved&&s&&_agGBNorm(s.get(a))!==saved){try{s.store(a,saved)}catch(_){}}},[a,s,saved]);var setP=(0,H.useCallback)(next=>{var nv=typeof next==="function"?next(vRef.current):next,norm=_agGBNorm(nv);if(!norm)return;vRef.current=norm;_agGBWrite(a,norm);setV(norm)},[a,setV]);return[v,setP]}`
	if strings.Contains(content, shdTarget) {
		content = strings.Replace(content, shdTarget, shdRepl, 1)
		modified = true
	} else if strings.Contains(content, qhdTarget) {
		content = strings.Replace(content, qhdTarget, qhdRepl, 1)
		modified = true
	} else if strings.Contains(content, d6cTarget) {
		content = strings.Replace(content, d6cTarget, d6cRepl, 1)
		modified = true
	} else if strings.Contains(content, ucdTarget) {
		content = strings.Replace(content, ucdTarget, ucdRepl, 1)
		modified = true
	}

	// 2. Replace u0d (v2.43.0) / iHd (v2.42.0) / pdd (v2.41.1) so default is deterministic.
	w0dTarget := `var w0d=()=>{var {product:a}=vL(),b=P_(),c=Od()?.core.storageService,d=phd(a.isGoogleInternal),[f]=(0,I.useState)(()=>Wqa()?"none":qhd(c).some(v0d)?"project":"status"),g=b||f==="none"?f:"project",[h,k]=shd(a.isGoogleInternal,g),l=(0,I.useRef)(!1);(0,I.useEffect)(()=>{b&&!l.current&&(l.current=!0,c&&!c.get(d)&&k(g))},[b,c,d,g,k]);return[h,k]};`
	w0dRepl := `var w0d=()=>{var {product:a}=vL(),g=Wqa()?"none":"project";return shd(a.isGoogleInternal,g)};`
	u0dTarget := `var u0d=()=>{var {product:a}=wL(),b=P_(),c=Od()?.core.storageService,d=nhd(a.isGoogleInternal),[f]=(0,I.useState)(()=>Wqa()?"none":ohd(c).some(t0d)?"project":"status"),g=b||f==="none"?f:"project",[h,k]=qhd(a.isGoogleInternal,g),l=(0,I.useRef)(!1);(0,I.useEffect)(()=>{b&&!l.current&&(l.current=!0,c&&!c.get(d)&&k(g))},[b,c,d,g,k]);return[h,k]};`
	u0dRepl := `var u0d=()=>{var {product:a}=wL(),g=Wqa()?"none":"project";return qhd(a.isGoogleInternal,g)};`
	ihdTarget := `var iHd=()=>{var {product:a}=SK(),b=g0(),c=Md()?.core.storageService,d=a6c(a.isGoogleInternal),[f]=(0,H.useState)(()=>Lqa()?"none":b6c(c).some(hHd)?"project":"status"),g=b||f==="none"?f:"project",[h,k]=d6c(a.isGoogleInternal,g),l=(0,H.useRef)(!1);(0,H.useEffect)(()=>{b&&!l.current&&(l.current=!0,c&&!c.get(d)&&k(g))},[b,c,d,g,k]);return[h,k]};`
	ihdRepl := `var iHd=()=>{var {product:a}=SK(),g=Lqa()?"none":"project";return d6c(a.isGoogleInternal,g)};`
	pddTarget := `var pdd=()=>{var {product:a}=uJ(),b=g0(),c=Ld()?.core.storageService,d=tcd(a.isGoogleInternal),[f]=(0,H.useState)(()=>rqa()?"none":i0(c?.get("sidebar_collapsed_sections")).some(odd)?"project":"status"),g=b||f==="none"?f:"project",[h,k]=ucd(a.isGoogleInternal,g),l=(0,H.useRef)(!1);(0,H.useEffect)(()=>{b&&!l.current&&(l.current=!0,c&&!c.get(d)&&k(g))},[b,c,d,g,k]);return[h,k]};`
	pddRepl := `var pdd=()=>{var {product:a}=uJ(),g=rqa()?"none":"project";return ucd(a.isGoogleInternal,g)};`
	if strings.Contains(content, w0dTarget) {
		content = strings.Replace(content, w0dTarget, w0dRepl, 1)
		modified = true
	} else if strings.Contains(content, u0dTarget) {
		content = strings.Replace(content, u0dTarget, u0dRepl, 1)
		modified = true
	} else if strings.Contains(content, ihdTarget) {
		content = strings.Replace(content, ihdTarget, ihdRepl, 1)
		modified = true
	} else if strings.Contains(content, pddTarget) {
		content = strings.Replace(content, pddTarget, pddRepl, 1)
		modified = true
	}

	// 3. Prevent Ied() one-time NUX rollout from auto-enabling sidebar_inbox_mode and hijacking Group By to "status".
	iedTargetV243 := `return a.get("sidebar_inbox_mode_default_override_v1")!=="1"?(a.store("sidebar_inbox_mode_default_override_v1","1"),a.get("sidebar_inbox_mode")!=="true"&&a.store("sidebar_inbox_mode","true"),!0):f`
	iedReplV243 := `return a.get("sidebar_inbox_mode_default_override_v1")!=="1"?(a.store("sidebar_inbox_mode_default_override_v1","1"),f):f`
	iedTarget := `if(h&&(k=g,c.get("sidebar_inbox_mode_default_override_v1")!=="1"))try{c.store("sidebar_inbox_mode_default_override_v1","1"),c.get("sidebar_inbox_mode")!=="true"&&c.store("sidebar_inbox_mode","true"),k=!0}catch{k=g}`
	iedRepl := `if(h&&(k=g,c.get("sidebar_inbox_mode_default_override_v1")!=="1"))try{c.store("sidebar_inbox_mode_default_override_v1","1")}catch{}`
	if strings.Contains(content, iedTargetV243) {
		content = strings.Replace(content, iedTargetV243, iedReplV243, 1)
		modified = true
	} else if strings.Contains(content, iedTarget) {
		content = strings.Replace(content, iedTarget, iedRepl, 1)
		modified = true
	}

	// 4. Prevent fje() from downgrading saved "repo"/"location" to "project" when cloudEnabledProvider is false.
	fjeJTargetV2431 := `{logEvent:D}=yL(),E=AK(qK),[F,G]=w0d(),H=h||E||F!=="repo"&&F!=="location"?F:"project",M=P_(),`
	fjeJReplV2431 := `{logEvent:D}=yL(),E=AK(qK),[F,G]=w0d(),H=F,M=P_(),`
	fjeJTargetV243 := `{logEvent:D}=zL(),E=BK(rK),[F,G]=u0d(),H=h||E||F!=="repo"&&F!=="location"?F:"project",M=P_(),`
	fjeJReplV243 := `{logEvent:D}=zL(),E=BK(rK),[F,G]=u0d(),H=F,M=P_(),`
	fjeJTargetV242 := `{logEvent:B}=VK(),D=WJ(NJ),[E,F]=iHd(),G=g||D||E!=="repo"&&E!=="location"?E:"project",I=g0(),`
	fjeJReplV242 := `{logEvent:B}=VK(),D=WJ(NJ),[E,F]=iHd(),G=E,I=g0(),`
	fjeJTarget := `{logEvent:D}=xJ(),E=II(AI),[G,F]=pdd(),J=g||E||G!=="repo"&&G!=="location"?G:"project",L=g0(),`
	fjeJRepl := `{logEvent:D}=xJ(),E=II(AI),[G,F]=pdd(),J=G,L=g0(),`
	if strings.Contains(content, fjeJTargetV2431) {
		content = strings.Replace(content, fjeJTargetV2431, fjeJReplV2431, 1)
		modified = true
	} else if strings.Contains(content, fjeJTargetV243) {
		content = strings.Replace(content, fjeJTargetV243, fjeJReplV243, 1)
		modified = true
	} else if strings.Contains(content, fjeJTargetV242) {
		content = strings.Replace(content, fjeJTargetV242, fjeJReplV242, 1)
		modified = true
	} else if strings.Contains(content, fjeJTarget) {
		content = strings.Replace(content, fjeJTarget, fjeJRepl, 1)
		modified = true
	}

	// 5. Commit persistence G(Lb) / F(Nb) before telemetry so logging errors can never block saving.
	fjeAaTargetV243 := `ja=I.useCallback(Lb=>{D(ah.SIDEBAR_GROUP_BY_CHANGE,{extra:{groupBy:Lb,previousGroupBy:F}});G(Lb)},[G,F,D])`
	fjeAaReplV243 := `ja=I.useCallback(Lb=>{G(Lb);try{D(ah.SIDEBAR_GROUP_BY_CHANGE,{extra:{groupBy:Lb,previousGroupBy:F}})}catch(_){}},[G,F,D])`
	fjeAaTargetV242 := `aa=H.useCallback(Nb=>{B(bh.SIDEBAR_GROUP_BY_CHANGE,{extra:{groupBy:Nb,previousGroupBy:E}});F(Nb)},[F,E,B])`
	fjeAaReplV242 := `aa=H.useCallback(Nb=>{F(Nb);try{B(bh.SIDEBAR_GROUP_BY_CHANGE,{extra:{groupBy:Nb,previousGroupBy:E}})}catch(_){}},[F,E,B])`
	fjeAaTarget := `aa=H.useCallback(Hb=>{D(ch.SIDEBAR_GROUP_BY_CHANGE,{extra:{groupBy:Hb,previousGroupBy:G}});F(Hb)},[F,G,D])`
	fjeAaRepl := `aa=H.useCallback(Hb=>{F(Hb);try{D(ch.SIDEBAR_GROUP_BY_CHANGE,{extra:{groupBy:Hb,previousGroupBy:G}})}catch(_){}},[F,G,D])`
	if strings.Contains(content, fjeAaTargetV243) {
		content = strings.Replace(content, fjeAaTargetV243, fjeAaReplV243, 1)
		modified = true
	} else if strings.Contains(content, fjeAaTargetV242) {
		content = strings.Replace(content, fjeAaTargetV242, fjeAaReplV242, 1)
		modified = true
	} else if strings.Contains(content, fjeAaTarget) {
		content = strings.Replace(content, fjeAaTarget, fjeAaRepl, 1)
		modified = true
	}

	// 6. Prevent Rhe() from coercing "repo"/"location" display value to "project" or hiding those options.
	rheLTargetV2431 := `p=Exe()??(p?M:void 0);var K=a?.enabled&&!q?"status":p||b!=="repo"&&b!=="location"?b:"project";`
	rheLReplV2431 := `p=Exe()??(p?M:void 0);var K=a?.enabled&&!q?"status":b;`
	rheLTargetV243 := `p=Cxe()??(p?M:void 0);var K=a?.enabled&&!q?"status":p||b!=="repo"&&b!=="location"?b:"project";`
	rheLReplV243 := `p=Cxe()??(p?M:void 0);var K=a?.enabled&&!q?"status":b;`
	rheLTargetV242 := `K=mne()??(p?M:void 0),L=a?.enabled&&!q?"status":K||b!=="repo"&&b!=="location"?b:"project";`
	rheLReplV242 := `K=mne()??(p?M:void 0),L=a?.enabled&&!q?"status":b;`
	rheMTarget := `K=Sge()??(p?L:void 0),M=a?.enabled&&!q?"status":K||b!=="repo"&&b!=="location"?b:"project";`
	rheMRepl := `K=Sge()??(p?L:void 0),M=a?.enabled&&!q?"status":b;`
	if strings.Contains(content, rheLTargetV2431) {
		content = strings.Replace(content, rheLTargetV2431, rheLReplV2431, 1)
		modified = true
	} else if strings.Contains(content, rheLTargetV243) {
		content = strings.Replace(content, rheLTargetV243, rheLReplV243, 1)
		modified = true
	} else if strings.Contains(content, rheLTargetV242) {
		content = strings.Replace(content, rheLTargetV242, rheLReplV242, 1)
		modified = true
	} else if strings.Contains(content, rheMTarget) {
		content = strings.Replace(content, rheMTarget, rheMRepl, 1)
		modified = true
	}
	rhePTargetV243 := `L=[{value:"project",label:t},...(p?[{value:"repo",label:L},{value:"location",label:O}]:[]),{value:"status",label:P},{value:"none",label:Q}];`
	rhePReplV243 := `L=[{value:"project",label:t},{value:"repo",label:L},{value:"location",label:O},{value:"status",label:P},{value:"none",label:Q}];`
	rhePTargetV242 := `P=[{value:"project",label:t},...(K?[{value:"repo",label:P},{value:"location",label:Q}]:[]),{value:"status",label:R},{value:"none",label:S}];`
	rhePReplV242 := `P=[{value:"project",label:t},{value:"repo",label:P},{value:"location",label:Q},{value:"status",label:R},{value:"none",label:S}];`
	rheNTarget := `N=[{value:"project",label:t},...(K?[{value:"repo",label:N},{value:"location",label:Q}]:[]),{value:"status",label:R},{value:"none",label:S}];`
	rheNRepl := `N=[{value:"project",label:t},{value:"repo",label:N},{value:"location",label:Q},{value:"status",label:R},{value:"none",label:S}];`
	if strings.Contains(content, rhePTargetV243) {
		content = strings.Replace(content, rhePTargetV243, rhePReplV243, 1)
		modified = true
	} else if strings.Contains(content, rhePTargetV242) {
		content = strings.Replace(content, rhePTargetV242, rhePReplV242, 1)
		modified = true
	} else if strings.Contains(content, rheNTarget) {
		content = strings.Replace(content, rheNTarget, rheNRepl, 1)
		modified = true
	}

	// 7. Keep all 5 Group By options consistently present in Xge() as well.
	xgeOTargetV243 := `O=["project",...(t||K?["repo","location"]:[]),"status","none"];`
	xgeOReplV243 := `O=["project","repo","location","status","none"];`
	xgeNTargetV242 := `N=["project",...(t||K?["repo","location"]:[]),"status","none"];`
	xgeNReplV242 := `N=["project","repo","location","status","none"];`
	xgePTarget := `P=["project",...(t||K?["repo","location"]:[]),"status","none"];`
	xgePRepl := `P=["project","repo","location","status","none"];`
	if strings.Contains(content, xgeOTargetV243) {
		content = strings.Replace(content, xgeOTargetV243, xgeOReplV243, 1)
		modified = true
	} else if strings.Contains(content, xgeNTargetV242) {
		content = strings.Replace(content, xgeNTargetV242, xgeNReplV242, 1)
		modified = true
	} else if strings.Contains(content, xgePTarget) {
		content = strings.Replace(content, xgePTarget, xgePRepl, 1)
		modified = true
	}

	if modified && strings.Contains(content, "__agGroupByPersistPatch") {
		fmt.Println("[web-patch] Successfully patched sidebar Group By persistence (__agGroupByPersistPatch)")
	} else {
		fmt.Fprintln(os.Stderr, "[web-patch] WARNING: sidebar Group By persistence patterns did not match in main.js")
	}
	return content, modified
}

// VerifyGroupByPersistence verifies all required sidebar Group By persistence
// sub-patches are present in patched main.js content, returning any failed check names.
func VerifyGroupByPersistence(content string) []string {
	checks := []struct {
		name string
		ok   bool
	}{
		{"groupby_persist:marker", strings.Contains(content, "__agGroupByPersistPatch")},
		{"groupby_persist:ucd_sync_cookie", strings.Contains(content, `function _agGBRead(key,svc)`) && strings.Contains(content, `function _agGBWrite(key,val)`) && strings.Contains(content, `pg_groupby_`)},
		{"groupby_persist:pdd_deterministic", strings.Contains(content, `var w0d=()=>{var {product:a}=vL(),g=Wqa()?"none":"project";return shd(a.isGoogleInternal,g)};`) || strings.Contains(content, `var u0d=()=>{var {product:a}=wL(),g=Wqa()?"none":"project";return qhd(a.isGoogleInternal,g)};`) || strings.Contains(content, `var iHd=()=>{var {product:a}=SK(),g=Lqa()?"none":"project";return d6c(a.isGoogleInternal,g)};`) || strings.Contains(content, `var pdd=()=>{var {product:a}=uJ(),g=rqa()?"none":"project";return ucd(a.isGoogleInternal,g)};`)},
		{"groupby_persist:ied_no_force_inbox", !strings.Contains(content, `c.get("sidebar_inbox_mode")!=="true"&&c.store("sidebar_inbox_mode","true")`) && !strings.Contains(content, `a.get("sidebar_inbox_mode")!=="true"&&a.store("sidebar_inbox_mode","true")`)},
		{"groupby_persist:fje_no_cloud_downgrade", strings.Contains(content, `{logEvent:D}=yL(),E=AK(qK),[F,G]=w0d(),H=F,M=P_(),`) || strings.Contains(content, `{logEvent:D}=zL(),E=BK(rK),[F,G]=u0d(),H=F,M=P_(),`) || strings.Contains(content, `{logEvent:B}=VK(),D=WJ(NJ),[E,F]=iHd(),G=E,I=g0(),`) || strings.Contains(content, `{logEvent:D}=xJ(),E=II(AI),[G,F]=pdd(),J=G,L=g0(),`)},
		{"groupby_persist:fje_persist_before_log", strings.Contains(content, `ja=I.useCallback(Lb=>{G(Lb);try{D(ah.SIDEBAR_GROUP_BY_CHANGE,{extra:{groupBy:Lb,previousGroupBy:F}})}catch(_){}},[G,F,D])`) || strings.Contains(content, `aa=H.useCallback(Nb=>{F(Nb);try{B(bh.SIDEBAR_GROUP_BY_CHANGE,{extra:{groupBy:Nb,previousGroupBy:E}})}catch(_){}},[F,E,B])`) || strings.Contains(content, `aa=H.useCallback(Hb=>{F(Hb);try{D(ch.SIDEBAR_GROUP_BY_CHANGE,{extra:{groupBy:Hb,previousGroupBy:G}})}catch(_){}},[F,G,D])`)},
		{"groupby_persist:rhe_no_downgrade", (strings.Contains(content, `p=Exe()??(p?M:void 0);var K=a?.enabled&&!q?"status":b;`) && strings.Contains(content, `L=[{value:"project",label:t},{value:"repo",label:L},{value:"location",label:O},{value:"status",label:P},{value:"none",label:Q}];`)) || (strings.Contains(content, `p=Cxe()??(p?M:void 0);var K=a?.enabled&&!q?"status":b;`) && strings.Contains(content, `L=[{value:"project",label:t},{value:"repo",label:L},{value:"location",label:O},{value:"status",label:P},{value:"none",label:Q}];`)) || (strings.Contains(content, `K=mne()??(p?M:void 0),L=a?.enabled&&!q?"status":b;`) && strings.Contains(content, `P=[{value:"project",label:t},{value:"repo",label:P},{value:"location",label:Q},{value:"status",label:R},{value:"none",label:S}];`)) || (strings.Contains(content, `K=Sge()??(p?L:void 0),M=a?.enabled&&!q?"status":b;`) && strings.Contains(content, `N=[{value:"project",label:t},{value:"repo",label:N},{value:"location",label:Q},{value:"status",label:R},{value:"none",label:S}];`))},
		{"groupby_persist:xge_all_options", strings.Contains(content, `O=["project","repo","location","status","none"];`) || strings.Contains(content, `N=["project","repo","location","status","none"];`) || strings.Contains(content, `P=["project","repo","location","status","none"];`)},
	}
	var failed []string
	for _, c := range checks {
		if !c.ok {
			failed = append(failed, c.name)
		}
	}
	return failed
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
