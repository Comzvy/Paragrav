package webpatch

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	reVerifyTermSandboxFalse    = regexp.MustCompile(`(?:enableTerminalSandbox|\[[A-Za-z0-9_$]+\.ENABLE_TERMINAL_SANDBOX\]):!1,\s*(?:cascadeAutoExecutionPolicy|\[[A-Za-z0-9_$]+\.CASCADE_AUTO_EXECUTION_POLICY\]):`)
	reVerifyDefaultSandboxFalse = regexp.MustCompile(`default:return[^{]*\{sandboxMode:!1,\s*autoExecutionPolicy:[A-Za-z0-9_$]+\.CascadeCommandsAutoExecution\.EAGER`)
)

var (
	reTermAutoResize = MustCompileBackref(
		`useAutoResize\(([A-Za-z0-9_$]+),([A-Za-z0-9_$]+),([A-Za-z0-9_$]+)\)\{\(0,([A-Za-z0-9_$]+)\.useEffect\)\(\(\)=>\{if\(\1&&\2\)\{var\s+([A-Za-z0-9_$]+)=new\s+([A-Za-z0-9_$]+);\1\.loadAddon\(\5\);`+
			`var\s+([A-Za-z0-9_$]+)=new ResizeObserver\(([A-Za-z0-9_$]+)=>\{if\(\8&&\8\.length!==0&&\(\8=([A-Za-z0-9_$]+)\(\5\)\)&&\8\.cols>0&&\8\.rows>0\)\{`+
			`let\s+([A-Za-z0-9_$]+)=\9\(\5\);\10&&\5\._terminal&&!isNaN\(\10\.cols\)&&!isNaN\(\10\.rows\)&&`+
			`\(\8=\5\._terminal\._core,\5\._terminal\.rows!==\10\.rows\|\|\5\._terminal\.cols!==\10\.cols\)&&`+
			`\(\8\._renderService\.clear\(\),\5\._terminal\.resize\(\10\.cols,\10\.rows\)\);\s*`+
			`\1\.cols>0&&\1\.rows>0&&\3\(\1\.cols,\1\.rows\)\}\}\);\7\.observe\(\2\);return\(\)=>\{\7\.disconnect\(\);\5\.dispose\(\)\}\}\},\[\1,\2,\3\]\)\}`,
		true,
	)

	reNotifDnbFinish = MustCompileBackref(`(if\()([A-Za-z0-9_$]+\([A-Za-z0-9_$]+,[A-Za-z0-9_$]+\([A-Za-z0-9_$]+\)\?\?void 0\)\)continue;f\.cascadeDone&&g\?\.\(\{soundFile:f\.cascadeDone\}\);\s*let\s+[A-Za-z0-9_$]+=[A-Za-z0-9_$]+\.annotations\?\.coordinator\?)`, true)
	reNotifUaeClear  = MustCompileBackref(`(async clearNotifications\(([A-Za-z0-9_$]+)\)\{this\.extensionApi\?this\.extensionApi\.clearBrowserNotifications\(\{cascadeId:\2\}\)\.catch\([A-Za-z0-9_$]+=>\{console\.error\("\[WebNotificationService\] Failed to clear notifications:",[A-Za-z0-9_$]+\)\}\):this\.isEmbedded\?\(\2=[A-Za-z0-9_$]+\(new\s+[A-Za-z0-9_$]+,\(new\s+[A-Za-z0-9_$]+\)\.setCascadeId\(\2\)\),[A-Za-z0-9_$]+\(\2\)\):)(this\.tracker\.clear\(\2\))\}`, false)
	reNotifDgbInview = MustCompileBackref(`([A-Za-z0-9_$]+\.dispatch\([A-Za-z0-9_$]+\(([A-Za-z0-9_$]+)=>\s*[A-Za-z0-9_$]+\.notificationService\.sendNotification\(\2\),[A-Za-z0-9_$]+\.product\.nameShort,\s*[A-Za-z0-9_$]+\.product\.soundFiles,\2=>\{[A-Za-z0-9_$]+\.notificationService\.playSound\?\.\(\2\)\},\2=>\{var\s+([A-Za-z0-9_$]+);if\(\3=)(document\.visibilityState==="visible"&&document\.hasFocus\(\))(\)\{)`, true)
	reNotifRouterNav = MustCompileBackref(`([A-Za-z0-9_$]+=[A-Za-z0-9_$]+=new\s+[A-Za-z0-9_$]+\(\{routeTree:[A-Za-z0-9_$]+,history:[A-Za-z0-9_$]+,InnerWrap:[A-Za-z0-9_$]+,context:[A-Za-z0-9_$]+,basepath:[A-Za-z0-9_$]+\.basepath,parseSearch:[A-Za-z0-9_$]+,stringifySearch:[A-Za-z0-9_$]+\}\))`, false)
	reNotifEaeSound  = MustCompileBackref(`function\s+([A-Za-z0-9_$]+)\(([A-Za-z0-9_$]+)\)\{return\s+((?:[A-Za-z0-9_$]+\([A-Za-z0-9_$]+\(\),"enable-notifications-settings"\)|[A-Za-z0-9_$]+\(\)\.getExperimentEnabled\("enable-notifications-settings"\)))&&\(\2\?\.getEnableSoundsForSpecialEvents\(\)\?\?!1\)\}`, false)

	reDefPrefTheme    = MustCompileBackref(`(function\s+[A-Za-z0-9_$]+\(([A-Za-z0-9_$]+)\)\{)(\2=\2\.rootProvider\.getState\(\)\.userConfig\?\.userSettings\?\.themeMode;return\s+\2!=null&&\2!==0\?\2:)1\}`, false)
	reDefPrefFontInit = regexp.MustCompile(`([A-Za-z0-9_$]+)=1,([A-Za-z0-9_$]+)=14;`)
	reDefPrefFontFn   = MustCompileBackref(`(function\s+[A-Za-z0-9_$]+\([A-Za-z0-9_$]+,[A-Za-z0-9_$]+,c=3,d=!1,f=([A-Za-z0-9_$]+),g=([A-Za-z0-9_$]+)\)\{\2=f;\3=[A-Za-z0-9_$]+\.includes\(g\)\?g:)14;`, false)
	reDefPrefUlFont   = regexp.MustCompile(`([A-Za-z0-9_$]+=[A-Za-z0-9_$]+\([A-Za-z0-9_$]+\.CONTRAST\)\?\?1,[A-Za-z0-9_$]+=[A-Za-z0-9_$]+\([A-Za-z0-9_$]+\.FONT_SIZE\)\?\?)14(,[A-Za-z0-9_$]+=[A-Za-z0-9_$]+\([A-Za-z0-9_$]+\.SCREEN_READER_MODE\)\?\?!1;)`)
	reDefPrefExtFont  = regexp.MustCompile(`([A-Za-z0-9_$]+=\(0,[A-Za-z0-9_$]+\.useSyncExternalStore\)\([A-Za-z0-9_$]+,\s*[A-Za-z0-9_$]+,[A-Za-z0-9_$]+\),[A-Za-z0-9_$]+=[A-Za-z0-9_$]+\([A-Za-z0-9_$]+\.FONT_SIZE\)\?\?)14,`)
	reDefPrefKgfFont  = MustCompileBackref(`(FONT_SIZE:\{custom:\{get:\(\{stateStore:[A-Za-z0-9_$]+,storageService:[A-Za-z0-9_$]+\}\)=>\{[^}]+\?\?)14\}`, false)

	reBrandPge  = MustCompileBackref(`function\s+([A-Za-z0-9_$]+)\(\)\{return\s+([A-Za-z0-9_$]+)\(\)\.split\("-"\)\.map\(([A-Za-z0-9_$]+)=>\3\.toLowerCase\(\)==="cli"\?"CLI":\3\.charAt\(0\)\.toUpperCase\(\)\+\3\.slice\(1\)\)\.join\(" "\)\}`, false)
	reBrandMono = MustCompileBackref(`var\s+([A-Za-z0-9_$]+)=\(\{size:([A-Za-z0-9_$]+),\.\.\.([A-Za-z0-9_$]+)\}\)=>([A-Za-z0-9_$]+)\.createElement\("svg",\{viewBox:"0 0 180 180",fill:"none",xmlns:"http://www\.w3\.org/2000/svg",width:\2,height:\2,\.\.\.\3\},\4\.createElement\("path",\{d:"M144\.248 149\.062[^"]+",fill:"currentColor"\}\)\);`, false)
	reBrandOnb  = MustCompileBackref(`var\s+([A-Za-z0-9_$]+)=\(\{className:([A-Za-z0-9_$]+)=""\}\)=>([A-Za-z0-9_$]+)\.createElement\("svg",\{viewBox:"14 15 178 178",fill:"none",xmlns:"http://www\.w3\.org/2000/svg",className:\2\},\3\.createElement\("path",\{d:"M175\.277 181\.636[^"]+",fill:"currentColor"\}\)\);`, false)
	reBrandNav  = MustCompileBackref(`var\s+([A-Za-z0-9_$]+)=\(\{className:([A-Za-z0-9_$]+)=""\}\)=>\{var\s+([A-Za-z0-9_$]+)=([A-Za-z0-9_$]+)\(\);return\s+([A-Za-z0-9_$]+)\.createElement\("div",\{className:\x60w-full h-full relative \$\{\2\}\x60\},\5\.createElement\("svg",\{width:"100%",height:"100%",viewBox:"0 0 96 96",fill:"none",xmlns:"http://www\.w3\.org/2000/svg"\},\5\.createElement\("g",\{clipPath:\x60url\(#\$\{\3\}clip0_6153_71\)\x60\},[\s\S]*?\5\.createElement\("clipPath",\{id:\x60\$\{\3\}clip0_6153_71\x60\},\5\.createElement\("rect",\{width:"96",height:"96",fill:"white"\}\)\)\)\)\)\};`, true)

	reDisableTabMenu     = MustCompileBackref(`([A-Za-z0-9_$]+)=[A-Za-z0-9_$]+\?\{id:"open-in-new-tab",label:\1,icon:[A-Za-z0-9_$]+\("open_in_new"\),testId:"conversation-open-in-new-tab-menu-item",onClick:[A-Za-z0-9_$]+\}:void 0;`, false)
	reDisableTabShortcut = regexp.MustCompile(`var\s+([A-Za-z0-9_$]+)=\[\{id:"conversation\.openInNewTab",category:"navigation",getLabel:\(\)=>chrome\.i18n\.getMessage\("2143449858711759930"\),gesturesFor:[A-Za-z0-9_$]+=>\{[^}]+\}\}\]`)
	reDisableTabMedia    = MustCompileBackref(`([A-Za-z0-9_$]+)=\1\.runtimeEnvironment\?\.host;var\s+([A-Za-z0-9_$]+)=[A-Za-z0-9_$]+&&\1!==void 0&&fj\(ej\.Web,\1\)&&!gj\(\1\),`, false)

	// Structural regexes for Desktop swipe, Settings menu swipe, Context/Quota indicator, and Embedded Settings screens
	reDeskSwipeDef = MustCompileBackref(
		`var\s+([A-Za-z0-9_$]+)=1/3;function\s+([A-Za-z0-9_$]+)\(a,b\)\{if\(!\(a<b\.left\+24\|\|a>b\.right-24\)\)\{var c=b\.width\*\1;if\(a<=b\.left\+c\)return"left";if\(a>=b\.right-c\)return"right"\}\}\n?`+
			`function\s+([A-Za-z0-9_$]+)\(a\)\{var b=([A-Za-z0-9_$]+)\(a\),c=\(0,([A-Za-z0-9_$]+)\.useRef\)\(null\),d=\(0,\5\.useRef\)\(null\),[\s\S]*?return a\.left\|\|a\.right\?h:void 0\};`,
		true,
	)
	reDeskSwipeCall = MustCompileBackref(
		`([A-Za-z0-9_$]+)=([A-Za-z0-9_$]+)\(\{left:!([A-Za-z0-9_$]+)\|\|([A-Za-z0-9_$]+)\|\|([A-Za-z0-9_$]+)&&!([A-Za-z0-9_$]+)\?void 0:\{isOpen:\6,setOpen:([A-Za-z0-9_$]+)\},right:!\(\3&&([A-Za-z0-9_$]+)&&([A-Za-z0-9_$]+)\)\|\|([A-Za-z0-9_$]+)\|\|([A-Za-z0-9_$]+)&&\6\?void 0:\{isOpen:([A-Za-z0-9_$]+),setOpen:([A-Za-z0-9_$]+)\}\}\)`,
		false,
	)
	reDeskSwipeBackdrop = regexp.MustCompile(
		`([A-Za-z0-9_$]+\.createElement\("div",\{)(className:"absolute inset-0 bg-black/25 z-\[5999\] transition-opacity duration-300 motion-reduce:transition-none",style:\{opacity:[A-Za-z0-9_$]+\?0:1,pointerEvents:[A-Za-z0-9_$]+\?"none":"auto"\},onClick:\(\)=>\{var [A-Za-z0-9_$]+=[A-Za-z0-9_$]+\(\);[A-Za-z0-9_$]+&&[A-Za-z0-9_$]+\([A-Za-z0-9_$]+\(\{panelScope:[A-Za-z0-9_$]+,isOpen:!1\}\)\)\}\})`,
	)

	reSettingsMenuDef = MustCompileBackref(
		`function\s+([A-Za-z0-9_$]+)\(\)\{var a=([A-Za-z0-9_$]+)\(([A-Za-z0-9_$]+)\),b=\2\(([A-Za-z0-9_$]+)\),c=\2\(([A-Za-z0-9_$]+)\),d=\2\(([A-Za-z0-9_$]+)\),f=JSON\.stringify\(\[a,b,c,d\]\),\[g,h\]=\(0,([A-Za-z0-9_$]+)\.useState\)\(null\);`+
			`a=g===f;b=([A-Za-z0-9_$]+)\(\);c=chrome\.i18n\.getMessage\("4443708753465469855"\);return\s+([A-Za-z0-9_$]+)\.createElement\(\9\.Fragment,null,`+
			`\9\.createElement\("div",\{className:"h-12 w-full bg-background flex items-center px-16 shrink-0 z-20"\},`+
			`\9\.createElement\("div",\{className:"flex items-center gap-1\.5 select-none"(?:,"data-testid":"settings-fullscreen-breadcrumbs")?\},`+
			`b\.map\(\(k,l,m\)=>\9\.createElement\(\9\.Fragment,\{key:\x60\$\{l\}-\$\{k\}\x60\},\9\.createElement\("span",\s*\{className:"text-sm font-medium text-muted-foreground"\},\s*k\),`+
			`l<m\.length-1&&\9\.createElement\(([A-Za-z0-9_$]+),\{name:"chevron_right",size:14,className:"text-muted-foreground/60 shrink-0"\}\)\)\)\)\),`+
			`\9\.createElement\("button",\{onClick:\(\)=>\{h\(f\)\},className:"absolute top-2 left-4 z-30 p-1\.5 rounded-md hover:bg-muted text-muted-foreground hover:text-foreground transition-colors","aria-label":c\},`+
			`\9\.createElement\(\10,\{name:"menu",size:20\}\)\),`+
			`a&&\9\.createElement\(\9\.Fragment,null,`+
			`\9\.createElement\("div",\{className:"absolute inset-0 bg-black/45 z-40 transition-opacity animate-in fade-in",\s*onClick:\(\)=>\s*\{h\(null\)\}\}\),`+
			`\9\.createElement\("div",\{className:"surface-opaque absolute left-0 top-0 bottom-0 w-\[240px\] bg-sidebar z-50 shadow-2xl flex flex-col animate-in slide-in-from-left duration-200"\},`+
			`\9\.createElement\("div",\{className:"flex justify-end items-center px-4 py-2"\},`+
			`\9\.createElement\("button",\{onClick:\(\)=>\{h\(null\)\},className:"p-1 rounded hover:bg-muted text-muted-foreground hover:text-foreground"\},`+
			`\9\.createElement\(\10,\{name:"close",size:16\}\)\)\),`+
			`\9\.createElement\("div",\{className:"flex-1 overflow-hidden min-h-0"\},\s*\9\.createElement\(([A-Za-z0-9_$]+),null\)\)\)\)\)\};`,
		true,
	)

	reCtxIndicatorEhd = MustCompileBackref(`contextUsageIndicator:([A-Za-z0-9_$]+)&&([A-Za-z0-9_$]+)\?([A-Za-z0-9_$]+)\.createElement\(([A-Za-z0-9_$]+),\{conversationId:\2\}\):void 0,`, false)
	reCtxIndicatorAt  = MustCompileBackref(`function\s+([A-Za-z0-9_$]+)\(\{open:a,defaultOpen:b=!1,onOpenChange:c,onOpenChangeComplete:d,placement:f="bottom-start",matchTriggerWidth:g=!1,children:h,openOnMouseDown:k=!1,modal:l,disableMobileSheet:m=!1\}\)\{var \[n,p\]=([A-Za-z0-9_$]+)\.useState\(b\),q=a!==void 0,r=q\?a:n,t=([A-Za-z0-9_$]+)\(\)&&!m,`, false)
	reCtxIndicatorVwe = regexp.MustCompile(`(b\?\.store\("contextUsageIndicatorEnabled",\s*String\(c\)\)),(f\(await d\([A-Za-z0-9_$]+\(a,\{contextUsageIndicatorEnabled:c\}\)\)\))`)
	reCtxIndicatorJyd = regexp.MustCompile(`function\s+([A-Za-z0-9_$]+)\(a\)\{a=([A-Za-z0-9_$]+)\(a\);return\s+([A-Za-z0-9_$]+)\(a,\{selector:([A-Za-z0-9_$]+),equalityFn:([A-Za-z0-9_$]+)\}\)\};`)
	reCtxIndicatorLyd = MustCompileBackref(
		`function\s+([A-Za-z0-9_$]+)\(\{conversationId:a\}\)\{var b=([A-Za-z0-9_$]+)\(a\),c=([A-Za-z0-9_$]+)\(\);a=([A-Za-z0-9_$]+)\(a\);c=c\?a:void 0;a=([A-Za-z0-9_$]+)\(\)\.get\("inputComponent"\)\?\.showModelUsage===!0;`+
			`var \[d,f\]=\(0,([A-Za-z0-9_$]+)\.useState\)\(!1\),g=([A-Za-z0-9_$]+)\(\),h=\(0,\6\.useCallback\)\(p=>\{p&&g\(\);f\(p\)\},\[g\]\);if\(!b\)return null;`+
			`var k=Math\.round\(b\.usedFraction\*100\),l=String\(k\),m=b\.usedFraction>=\.8,n=chrome\.i18n\.getMessage\("4258947925331040149",\[l\]\);`+
			`l=chrome\.i18n\.getMessage\("3770515900952177614",\[l\]\);return\s+\6\.createElement\(([A-Za-z0-9_$]+),\{open:d,onOpenChange:h,placement:"top-end"\},`+
			`\6\.createElement\(([A-Za-z0-9_$]+),\{asChild:!0\},\6\.createElement\(([A-Za-z0-9_$]+),\s*\{variant:"ghost",size:"icon-lg","data-testid":"context-usage-indicator","aria-label":b\.compactedSinceLastCall\?n:l,className:([A-Za-z0-9_$]+)\("rounded-full",m\?"text-warning":"text-muted-foreground"\)\},`+
			`\6\.createElement\(([A-Za-z0-9_$]+),\{fraction:b\.usedFraction\}\)\)\),\6\.createElement\(([A-Za-z0-9_$]+),\{className:"w-80 !p-0",scrollable:!0,"data-testid":"context-usage-popover"\},`+
			`\6\.createElement\(([A-Za-z0-9_$]+),\{summary:b,percent:k\}\),a&&\6\.createElement\(([A-Za-z0-9_$]+),\{quotaScope:c\}\)\)\)\}\n`+
			`function\s+\15\(\{quotaScope:a\}\)\{return\s+([A-Za-z0-9_$]+)\(a\)\?null:\6\.createElement\("div",\{className:"border-t border-border px-1 py-2"\},\6\.createElement\(([A-Za-z0-9_$]+)\.Provider,\{value:a\},\6\.createElement\(([A-Za-z0-9_$]+),null\)\)\)\}`,
		true,
	)

	reEmbedRegistry = regexp.MustCompile(`(\{screen:"Customizations",section:"agent"\},(\s*))(\{screen:"Environments",\s*section:"system"\},(?:\{screen:"Devices",section:"system"\},)?\{screen:"Credentials",section:"system"\})`)
	reEmbedKeywords = regexp.MustCompile(`(Voice:\["speech","audio"\])(\};function\s+[A-Za-z0-9_$]+\(a\)\{)`)
	reEmbedSwitch   = MustCompileBackref(`(case "Provide Feedback":return\s+([A-Za-z0-9_$]+)\.createElement\([A-Za-z0-9_$]+,null\);)(default:return null\}\})`, false)
	reEmbedDesktop1 = regexp.MustCompile(`(function\s+[A-Za-z0-9_$]+\(\{isOpen:a=!0(?:,suppressInitialAnnouncement:b=!1)?\}=\{\}\)\{var \{redirectScreen:([A-Za-z0-9_$]+)\}=([A-Za-z0-9_$]+)\(\),)`)
	reEmbedDesktop2 = MustCompileBackref(`(\(0,([A-Za-z0-9_$]+)\.useEffect\)\(\(\)=>\{[^}]*fireEvent\("settings_page_viewed",\{extra:\{screen:([A-Za-z0-9_$]+)\}\}\)\},\[[^\]]+\]\);)(return\s+([A-Za-z0-9_$]+)\(\)\?|[A-Za-z0-9_$]+=\5\(\);)`, false)
	reEmbedDeskRend = MustCompileBackref(`(([A-Za-z0-9_$]+)==="Running"&&([A-Za-z0-9_$]+)\.createElement\([A-Za-z0-9_$]+,null\),[A-Za-z0-9_$]+&&([A-Za-z0-9_$]+)==="Credentials"&&\3\.createElement\([A-Za-z0-9_$]+,null\)\))(,\3\.createElement\([A-Za-z0-9_$]+,\{shownScreen:\4,screenStatus:[A-Za-z0-9_$]+,isOpen:a\}\))`, false)
	reEmbedSectionComp = regexp.MustCompile(`var\s+[A-Za-z0-9_$]+=[A-Za-z0-9_$]+\.createContext\(!1\),([A-Za-z0-9_$]+)=\(\{title:[^)]*description:[^)]*children:`)
)

// PatchSideQuestionInsert (21/26) fixes Side Question 'Insert into main conversation'
// when main composer is occluded by mobile sheet/popover/maximized pane.
func PatchSideQuestionInsert(content string) (string, bool) {
	if strings.Contains(content, "__agSideQuestionInsertPatch") {
		fmt.Println("[web-patch] Side Question insert patch already present in main.js")
		return content, false
	}

	target := `function $3d(){var a=Oo();return(0,H.useCallback)((b,c)=>{var d=Y3d(b);` +
		`if(!d)return b=chrome.i18n.getMessage("1163139018942583340"),a({tag:"side-question-composer-unavailable",` +
		`title:b}),!1;` +
		`b=d._rootElement;var f=b!==null&&b.contains(document.activeElement);` +
		`HHd(d,()=>{L7a(d,c,{skipDomSelection:!f})});return!0},[a])};`

	repl := `function $3d(){/*__agSideQuestionInsertPatch*/var a=Oo(),_st=Dl(),_cl=S2(),_ps=oQ(),_pr=xGd();` +
		`return(0,H.useCallback)((b,c)=>{var _cid=b,_ref,d;a:{if(d=X3d.get(b)){d=Array.from(d);` +
		`for(var _i=d.length-1;_i>=0;_i--){let _ed=d[_i].current?.lexicalRef.current;if(_ed){_ref=d[_i].current;d=_ed;break a}}}` +
		`d=Y3d(b)}if(!d)return b=chrome.i18n.getMessage("1163139018942583340"),a({tag:"side-question-composer-unavailable",` +
		`title:b}),!1;` +
		`b=d._rootElement;var f=b!==null&&b.contains(document.activeElement);` +
		`if(GHd.has(d)){HHd(d,()=>{L7a(d,c,{skipDomSelection:!f})})}else{` +
		`var _occ=_pr==="stacked"||_pr==="popover"||_pr==="maximized",` +
		`_prev=_occ?_st.getState()?.inputDrafts?.drafts?.[_cid]:void 0;` +
		`if(_occ){try{_prev?.editorStateJson?.root?.children?.length?` +
		`d.setEditorState(nu(d,_prev.editorStateJson),{tag:"input-draft-sync"}):` +
		`Yy(d,{discrete:!0,skipDomSelection:!0,tag:"input-draft-sync"})}catch(_){}}` +
		`L7a(d,c,{skipDomSelection:!f});` +
		`if(_occ){try{var _json=Py(d.getEditorState().toJSON()),` +
		`_media=_prev?.media??IHd(_ref?.getMediaAttachments?.()??[]);` +
		`_st.dispatch(i8a({scope:_cid,draft:{editorStateJson:_json,media:_media}}))}catch(_){}}}` +
		`_pr==="stacked"||_pr==="popover"?_ps&&_cl(_ps):_pr==="maximized"&&_st.dispatch(dLa(!1));` +
		`return!0},[a,_st,_cl,_ps,_pr])};`

	targetV2431 := `function fzd(){var a=wp();return(0,I.useCallback)((b,c)=>{var d=dzd(b);` +
		`if(!d)return b=chrome.i18n.getMessage("1163139018942583340"),a({tag:"side-question-composer-unavailable",` +
		`title:b}),!1;` +
		`b=d._rootElement;var f=b!==null&&b.contains(document.activeElement);` +
		`$yd(d,()=>{D9a(d,c,{skipDomSelection:!f})});return!0},[a])};`

	replV2431 := `function fzd(){/*__agSideQuestionInsertPatch*/var a=wp(),_st=Jl(),_cl=b_(),_ps=(0,I.useContext)(XJ),_pr=zAd();` +
		`return(0,I.useCallback)((b,c)=>{var _cid=b,_ref;var d;a:{if(d=czd.get(b)){d=Array.from(d);` +
		`for(var _i=d.length-1;_i>=0;_i--){let _ed=d[_i].current?.lexicalRef.current;if(_ed){_ref=d[_i].current;d=_ed;break a}}}` +
		`d=dzd(b)}if(!d)return b=chrome.i18n.getMessage("1163139018942583340"),a({tag:"side-question-composer-unavailable",` +
		`title:b}),!1;` +
		`b=d._rootElement;var f=b!==null&&b.contains(document.activeElement);` +
		`if(Zyd.has(d)){$yd(d,()=>{D9a(d,c,{skipDomSelection:!f})})}else{` +
		`var _occ=_pr==="stacked"||_pr==="popover"||_pr==="maximized",` +
		`_prev=_occ?_st.getState()?.inputDrafts?.drafts?.[_cid]:void 0;` +
		`if(_occ){try{_prev?.editorStateJson?.root?.children?.length?` +
		`d.setEditorState(Ju(d,_prev.editorStateJson),{tag:"input-draft-sync"}):` +
		`tz(d,{discrete:!0,skipDomSelection:!0,tag:"input-draft-sync"})}catch(_){}}` +
		`D9a(d,c,{skipDomSelection:!f});` +
		`if(_occ){try{var _json=lz(d.getEditorState().toJSON()),` +
		`_media=_prev?.media??azd(_ref?.getMediaAttachments?.()??[]);` +
		`_st.dispatch(a$a({scope:_cid,draft:{editorStateJson:_json,media:_media}}))}catch(_){}}}` +
		`_pr==="stacked"||_pr==="popover"?_ps&&_cl(_ps):_pr==="maximized"&&_st&&_st.dispatch(MMa(!1));` +
		`return!0},[a,_st,_cl,_ps,_pr])};`

	if strings.Contains(content, target) {
		content = strings.Replace(content, target, repl, 1)
		fmt.Println("[web-patch] Successfully patched Side Question insert (__agSideQuestionInsertPatch)")
		return content, true
	}
	if strings.Contains(content, targetV2431) {
		content = strings.Replace(content, targetV2431, replV2431, 1)
		fmt.Println("[web-patch] Successfully patched Side Question insert v2.43.1 (__agSideQuestionInsertPatch)")
		return content, true
	}
	fmt.Fprintln(os.Stderr, "[web-patch] WARNING: Side Question insert pattern did not match in main.js")
	return content, false
}

// PatchDesktopSwipe (22/26) enables interior-screen horizontal swipe in Desktop Mode
// for both Left Sidebar and Right Side Panel (including narrow popover mode).
func PatchDesktopSwipe(content string) (string, bool) {
	if strings.Contains(content, "__agDesktopSwipePatch") {
		fmt.Println("[web-patch] Desktop swipe patch already present in main.js")
		return content, false
	}

	wzdTarget := "var PBe=1/3;function QBe(a,b){if(!(a<b.left+24||a>b.right-24)){var c=b.width*PBe;if(a<=b.left+c)return\"left\";if(a>=b.right-c)return\"right\"}}\n" +
		"function RBe(a){var b=tk(a),c=(0,H.useRef)(null),d=(0,H.useRef)(null),f=(0,H.useCallback)(()=>{d.current!==null&&(clearTimeout(d.current),d.current=null)},[]),g=(0,H.useCallback)(()=>{f();c.current?.();c.current=null},[f]);(0,H.useEffect)(()=>()=>{g()},[g]);var h=(0,H.useCallback)(k=>{g();if(k.touches.length===1){var l=k.touches[0],m=k.currentTarget,n=l.target??k.target;if(n instanceof Element&&m.contains(n)&&(k=m.getBoundingClientRect(),!(k.width<=0))){var p=QBe(l.clientX,k);if(p&&(k=b.current[p])&&\n" +
		"!n.closest('input, textarea, select, [contenteditable]:not([contenteditable=\"false\"]), [role=\"textbox\"], [role=\"slider\"]')){var q=k.isOpen,r=q?p:p===\"left\"?\"right\":\"left\",t=r===\"left\"?-1:1,u=m.ownerDocument.defaultView??window,v=performance.now(),x=l.clientX,y=l.clientY,A=x,C=0,z=0,B=!1,D=!1,E=[{x,time:v}],F=R=>{for(let S=0;S<R.length;S++){let T=R[S];if(T.identifier===l.identifier&&T.target===l.target)return T}},G=()=>{var R=(A-x)*t;if(R>=64&&z-R<=24)return!0;if(C!==t)return!1;for(var S=performance.now();E.length>\n" +
		"1&&S-E[0].time>120;)E.shift();var T=E[0];S-=T.time;T=(A-T.x)*t;return R>=48&&T>=48&&S>=16&&T/S>=.5},I=()=>{var R=b.current[p];R&&R.isOpen===q&&R.setOpen(!q)},M=()=>{D=!0;d.current=null;I()},K=R=>{var S=performance.now(),T=R-A;T!==0&&(C=T>0?1:-1);A=R;E.length===1&&Math.abs(R-x)<=22&&(E[0].time=Math.max(E[0].time,S-16));for(E.push({x:R,time:S});E.length>2&&S-E[0].time>120;)E.shift();z=Math.max(z,(R-x)*t)},L=R=>{var S=R.touches.length===1?F(R.touches):void 0;if(S)if(D)R.cancelable&&R.preventDefault();\n" +
		"else{if(!B){var T=S.clientX-x,U=S.clientY-y;if(Math.hypot(T,U)<11){performance.now()-v>450?g():T*t>0&&K(S.clientX);return}if(!(T=performance.now()-v>450||Math.abs(T)<=2*Math.abs(U)||(T<0?\"left\":\"right\")!==r||R.defaultPrevented))a:{for(T=n;T&&T!==m;T=T.parentElement){var X=window.getComputedStyle(T);if(X.touchAction!==\"auto\"&&X.touchAction!==\"manipulation\"&&!/pan-(x|left|right)/.test(X.touchAction)){T=!0;break a}if(T instanceof HTMLElement&&(X.overflowX===\"auto\"||X.overflowX===\"scroll\")){U=T.scrollWidth-\n" +
		"T.clientWidth;var Z=X.direction===\"rtl\";X=Z?-U:0;Z=Z?0:U;if(U>1&&(r===\"left\"?T.scrollLeft<Z-1:T.scrollLeft>X+1)){T=!0;break a}}}T=!1}if(T){g();return}B=!0}R.cancelable&&R.preventDefault();K(S.clientX);R=(A-x)*t;R>=64&&z-R<=24?d.current===null&&(d.current=setTimeout(M,220)):f()}else g()},N=R=>{if(!F(R.touches)&&(g(),!D&&B)){var S=F(R.changedTouches);!S&&R.changedTouches.length>0||(S&&(S.clientX-A)*t>0&&K(S.clientX),G()&&I())}},P=R=>{F(R.touches)||g()},Q=()=>{D||g()};u.addEventListener(\"touchmove\",\n" +
		`L,{passive:!1});u.addEventListener("touchend",N);u.addEventListener("touchcancel",P);u.addEventListener("contextmenu",Q,!0);c.current=()=>{u.removeEventListener("touchmove",L);u.removeEventListener("touchend",N);u.removeEventListener("touchcancel",P);u.removeEventListener("contextmenu",Q,!0)}}}}},[f,g,b]);return a.left||a.right?h:void 0};`

	wzdRepl := `var PBe=1/3;function QBe(a,b,c,d){var f=c.left&&(c.left.isOpen?d==="left":d==="right"),` +
		`g=c.right&&(c.right.isOpen?d==="right":d==="left");` +
		"return f&&g?a<b.left+b.width/2?\"left\":\"right\":f?\"left\":g?\"right\":void 0}\n" +
		`function RBe(a){/*__agDesktopSwipePatch*/var b=tk(a),c=(0,H.useRef)(null),d=(0,H.useRef)(null),` +
		`f=(0,H.useCallback)(()=>{d.current!==null&&(clearTimeout(d.current),d.current=null)},[]),` +
		`g=(0,H.useCallback)(()=>{f();c.current?.();c.current=null},[f]);` +
		`(0,H.useEffect)(()=>()=>{g()},[g]);` +
		`(0,H.useEffect)(()=>{if(typeof window==="undefined"||typeof window.addEventListener!=="function")return;` +
		`var _om=k=>{if(k?.data?.type==="__ag_sidecar_swipe"&&k.data.direction==="right"&&` +
		`typeof k.origin==="string"&&/^https?:\/\/(localhost|127\.0\.0\.1)(:\d+)?$/i.test(k.origin)){` +
		`var _r=b.current.right;_r&&_r.isOpen&&_r.setOpen(!1)}};` +
		`window.addEventListener("message",_om);return()=>{window.removeEventListener("message",_om)}},[b]);` +
		`var h=(0,H.useCallback)(k=>{g();if(k.touches.length===1){var l=k.touches[0],m=k.currentTarget,n=l.target??k.target;` +
		`n instanceof Element||(n=n?.parentElement);` +
		`if(n instanceof Element&&m.contains(n)&&(k=m.getBoundingClientRect(),!(k.width<=0))){` +
		`var _doc=m.ownerDocument;` +
		`if(!(l.clientX<k.left+24||l.clientX>k.right-24)&&(b.current.left||b.current.right)&&` +
		`!n.closest('input, textarea, select, [contenteditable]:not([contenteditable="false"]), [role="textbox"], [role="slider"]')&&` +
		`!(_doc&&_doc.querySelector('.agy-picker-backdrop,.agy-remote-backdrop,.agy-ga-backdrop,.agy-cat-backdrop,.agy-ai-backdrop,[role="dialog"][data-state="open"],[role="dialog"][data-open],[role="alertdialog"][data-state="open"],[role="alertdialog"][data-open],[role="menu"][data-open],[data-radix-popper-content-wrapper],[data-bottom-sheet-popup]'))){` +
		`var p=void 0,q=!1,r="",t=0,_rc=k,v=_doc?.defaultView??window,u=performance.now(),` +
		`x=l.clientX,y=l.clientY,z=x,A=0,B=0,C=!1,D=!1,E=[{x,time:u}],` +
		`G=R=>{for(let S=0;S<R.length;S++){let T=R[S];if(T.identifier===l.identifier&&T.target===l.target)return T}},` +
		`I=()=>{var R=(z-x)*t;if(R>=64&&B-R<=24)return!0;if(A!==t)return!1;` +
		`for(var S=performance.now();E.length>1&&S-E[0].time>120;)E.shift();` +
		`var T=E[0];S-=T.time;T=(z-T.x)*t;return R>=48&&T>=48&&S>=16&&T/S>=.5},` +
		`K=()=>{var R=p?b.current[p]:void 0;R&&R.isOpen===q&&R.setOpen(!q)},` +
		`J=()=>{D=!0;d.current=null;K()},` +
		`M=R=>{var S=performance.now(),T=R-z;T!==0&&(A=T>0?1:-1);z=R;` +
		`E.length===1&&Math.abs(R-x)<=22&&(E[0].time=Math.max(E[0].time,S-16));` +
		`for(E.push({x:R,time:S});E.length>2&&S-E[0].time>120;)E.shift();B=Math.max(B,(R-x)*t)},` +
		`N=R=>{var S=R.touches.length===1?G(R.touches):void 0;if(S)if(D)R.cancelable&&R.preventDefault();` +
		`else{if(!C){var T=S.clientX-x,W=S.clientY-y;` +
		`if(Math.hypot(T,W)<11){performance.now()-u>450&&g();return}` +
		`var _dir=T<0?"left":"right",_side=QBe(x,_rc,b.current,_dir),_cfg=_side?b.current[_side]:void 0;` +
		`if(!_cfg||performance.now()-u>450||Math.abs(T)<=1.5*Math.abs(W)||R.defaultPrevented){g();return}` +
		`p=_side;q=_cfg.isOpen;r=_dir;t=r==="left"?-1:1;var _blk=!1;` +
		`a:{for(T=n;T&&T!==m;T=T.parentElement){var Z=v.getComputedStyle(T);` +
		`if(Z.touchAction!=="auto"&&Z.touchAction!=="manipulation"&&!/pan-(x|left|right)/.test(Z.touchAction)){_blk=!0;break a}` +
		`if(T instanceof HTMLElement&&(Z.overflowX==="auto"||Z.overflowX==="scroll")){W=T.scrollWidth-T.clientWidth;` +
		`var V=Z.direction==="rtl";Z=V?-W:0;V=V?0:W;` +
		`if(W>1&&(r==="left"?T.scrollLeft<V-1:T.scrollLeft>Z+1)){_blk=!0;break a}}}}` +
		`if(_blk){g();return}C=!0}` +
		`R.cancelable&&R.preventDefault();M(S.clientX);R=(z-x)*t;` +
		`R>=64&&B-R<=24?d.current===null&&(d.current=setTimeout(J,220)):f()}else g()},` +
		`O=R=>{if(!G(R.touches)&&(g(),!D&&C)){var S=G(R.changedTouches);` +
		`!S&&R.changedTouches.length>0||(S&&(S.clientX-z)*t>0&&M(S.clientX),I()&&K())}},` +
		`Q=R=>{G(R.touches)||g()},P=()=>{D||g()};` +
		`v.addEventListener("touchmove",N,{passive:!1});v.addEventListener("touchend",O);` +
		`v.addEventListener("touchcancel",Q);v.addEventListener("contextmenu",P,!0);` +
		`c.current=()=>{v.removeEventListener("touchmove",N);v.removeEventListener("touchend",O);` +
		`v.removeEventListener("touchcancel",Q);v.removeEventListener("contextmenu",P,!0)}}}}},[f,g,b]);` +
		`return a.left||a.right?h:void 0};`

	cdTarget := `Jb=RBe({left:!y||E||ka&&!k?void 0:{isOpen:k,setOpen:Pb},right:!(y&&ia&&Wa)||Ja||W&&k?void 0:{isOpen:aa,setOpen:Bb}})`
	cdRepl := `Jb=RBe({left:!y||E||(ka||Ja&&aa)&&!k?void 0:{isOpen:k,setOpen:Pb},right:!(y&&ia&&Wa)||W&&k?void 0:{isOpen:aa,setOpen:Bb}})`

	kdTarget := `H.createElement("div",{className:"absolute inset-0 bg-black/25 z-[5999] transition-opacity duration-300 motion-reduce:transition-none",` +
		`style:{opacity:b?0:1,pointerEvents:b?"none":"auto"},onClick:()=>{var f=d();f&&c(js({panelScope:f,isOpen:!1}))}})`
	kdRepl := `H.createElement("div",{"data-testid":"side-panel-popover-backdrop",` +
		`className:"absolute inset-0 bg-black/25 z-[5999] transition-opacity duration-300 motion-reduce:transition-none",` +
		`style:{opacity:b?0:1,pointerEvents:b?"none":"auto"},onClick:()=>{var f=d();f&&c(js({panelScope:f,isOpen:!1}))}})`

	wzdTargetV243 := "var KIe=1/3;function LIe(a,b){if(!(a<b.left+24||a>b.right-24)){var c=b.width*KIe;if(a<=b.left+c)return\"left\";if(a>=b.right-c)return\"right\"}}\n" +
		"function MIe(a){var b=vF(a),c=(0,I.useRef)(null),d=(0,I.useRef)(null),f=(0,I.useCallback)(()=>{d.current!==null&&(clearTimeout(d.current),d.current=null)},[]),g=(0,I.useCallback)(()=>{f();c.current?.();c.current=null},[f]);(0,I.useEffect)(()=>()=>{g()},[g]);var h=(0,I.useCallback)(k=>{g();if(k.touches.length===1){var l=k.touches[0],m=k.currentTarget,n=l.target??k.target;if(n instanceof Element&&m.contains(n)&&(k=m.getBoundingClientRect(),!(k.width<=0))){var p=LIe(l.clientX,k);if(p&&(k=b.current[p])&&\n" +
		"!n.closest('input, textarea, select, [contenteditable]:not([contenteditable=\"false\"]), [role=\"textbox\"], [role=\"slider\"]')){var q=k.isOpen,r=q?p:p===\"left\"?\"right\":\"left\",t=r===\"left\"?-1:1,u=m.ownerDocument.defaultView??window,v=performance.now(),x=l.clientX,y=l.clientY,A=x,C=0,z=0,B=!1,D=!1,E=[{x,time:v}],F=R=>{for(let S=0;S<R.length;S++){let T=R[S];if(T.identifier===l.identifier&&T.target===l.target)return T}},G=()=>{var R=(A-x)*t;if(R>=64&&z-R<=24)return!0;if(C!==t)return!1;for(var S=performance.now();E.length>\n" +
		"1&&S-E[0].time>120;)E.shift();var T=E[0];S-=T.time;T=(A-T.x)*t;return R>=48&&T>=48&&S>=16&&T/S>=.5},H=()=>{var R=b.current[p];R&&R.isOpen===q&&R.setOpen(!q)},M=()=>{D=!0;d.current=null;H()},K=R=>{var S=performance.now(),T=R-A;T!==0&&(C=T>0?1:-1);A=R;E.length===1&&Math.abs(R-x)<=22&&(E[0].time=Math.max(E[0].time,S-16));for(E.push({x:R,time:S});E.length>2&&S-E[0].time>120;)E.shift();z=Math.max(z,(R-x)*t)},L=R=>{var S=R.touches.length===1?F(R.touches):void 0;if(S)if(D)R.cancelable&&R.preventDefault();\n" +
		"else{if(!B){var T=S.clientX-x,U=S.clientY-y;if(Math.hypot(T,U)<11){performance.now()-v>450?g():T*t>0&&K(S.clientX);return}if(!(T=performance.now()-v>450||Math.abs(T)<=2*Math.abs(U)||(T<0?\"left\":\"right\")!==r||R.defaultPrevented))a:{for(T=n;T&&T!==m;T=T.parentElement){var V=window.getComputedStyle(T);if(V.touchAction!==\"auto\"&&V.touchAction!==\"manipulation\"&&!/pan-(x|left|right)/.test(V.touchAction)){T=!0;break a}if(T instanceof HTMLElement&&(V.overflowX===\"auto\"||V.overflowX===\"scroll\")){U=T.scrollWidth-\n" +
		"T.clientWidth;var X=V.direction===\"rtl\";V=X?-U:0;X=X?0:U;if(U>1&&(r===\"left\"?T.scrollLeft<X-1:T.scrollLeft>V+1)){T=!0;break a}}}T=!1}if(T){g();return}B=!0}R.cancelable&&R.preventDefault();K(S.clientX);R=(A-x)*t;R>=64&&z-R<=24?d.current===null&&(d.current=setTimeout(M,220)):f()}else g()},O=R=>{if(!F(R.touches)&&(g(),!D&&B)){var S=F(R.changedTouches);!S&&R.changedTouches.length>0||(S&&(S.clientX-A)*t>0&&K(S.clientX),G()&&H())}},P=R=>{F(R.touches)||g()},Q=()=>{D||g()};u.addEventListener(\"touchmove\",\n" +
		`L,{passive:!1});u.addEventListener("touchend",O);u.addEventListener("touchcancel",P);u.addEventListener("contextmenu",Q,!0);c.current=()=>{u.removeEventListener("touchmove",L);u.removeEventListener("touchend",O);u.removeEventListener("touchcancel",P);u.removeEventListener("contextmenu",Q,!0)}}}}},[f,g,b]);return a.left||a.right?h:void 0};`

	wzdReplV243 := strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(wzdRepl, "PBe", "KIe"), "QBe", "LIe"), "RBe", "MIe")
	wzdReplV243 = strings.ReplaceAll(wzdReplV243, "var b=tk(a),", "var b=vF(a),")
	wzdReplV243 = strings.ReplaceAll(wzdReplV243, "(0,H.", "(0,I.")

	cdTargetV243 := `Cb=MIe({left:!x||D||fa&&!h?void 0:{isOpen:h,setOpen:xb},right:!(x&&ca&&Ka)||kb||Y&&h?void 0:{isOpen:aa,setOpen:Jb}})`
	cdReplV243 := `Cb=MIe({left:!x||D||(fa||kb&&aa)&&!h?void 0:{isOpen:h,setOpen:xb},right:!(x&&ca&&Ka)||Y&&h?void 0:{isOpen:aa,setOpen:Jb}})`

	kdTargetV243 := `I.createElement("div",{className:"absolute inset-0 bg-black/25 z-[5999] transition-opacity duration-300 motion-reduce:transition-none",` +
		`style:{opacity:b?0:1,pointerEvents:b?"none":"auto"},onClick:()=>{var f=d();f&&c(Hs({panelScope:f,isOpen:!1}))}})`
	kdReplV243 := `I.createElement("div",{"data-testid":"side-panel-popover-backdrop",` +
		`className:"absolute inset-0 bg-black/25 z-[5999] transition-opacity duration-300 motion-reduce:transition-none",` +
		`style:{opacity:b?0:1,pointerEvents:b?"none":"auto"},onClick:()=>{var f=d();f&&c(Hs({panelScope:f,isOpen:!1}))}})`

	if strings.Contains(content, wzdTarget) && strings.Contains(content, cdTarget) && strings.Contains(content, kdTarget) {
		content = strings.Replace(content, wzdTarget, wzdRepl, 1)
		content = strings.Replace(content, cdTarget, cdRepl, 1)
		content = strings.Replace(content, kdTarget, kdRepl, 1)
		fmt.Println("[web-patch] Successfully patched Desktop Mode full-screen horizontal swipe (__agDesktopSwipePatch)")
		return content, true
	}
	if strings.Contains(content, wzdTargetV243) && strings.Contains(content, cdTargetV243) && strings.Contains(content, kdTargetV243) {
		content = strings.Replace(content, wzdTargetV243, wzdReplV243, 1)
		content = strings.Replace(content, cdTargetV243, cdReplV243, 1)
		content = strings.Replace(content, kdTargetV243, kdReplV243, 1)
		fmt.Println("[web-patch] Successfully patched Desktop Mode full-screen horizontal swipe (v2.43.0 __agDesktopSwipePatch)")
		return content, true
	}
	// Structural regex fallback (immune to minifier identifier renames / newlines)
	defIdx := reDeskSwipeDef.FindStringSubmatchIndex(content)
	callIdx := reDeskSwipeCall.FindStringSubmatchIndex(content)
	bdIdx := reDeskSwipeBackdrop.FindStringSubmatchIndex(content)
	if defIdx != nil && callIdx != nil && bdIdx != nil {
		cVar := submatchGroup(content, defIdx, 1)
		hitFn := submatchGroup(content, defIdx, 2)
		hookFn := submatchGroup(content, defIdx, 3)
		tkFn := submatchGroup(content, defIdx, 4)
		react := submatchGroup(content, defIdx, 5)
		sDefRepl := strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(wzdRepl, "PBe", cVar), "QBe", hitFn), "RBe", hookFn)
		sDefRepl = strings.ReplaceAll(sDefRepl, "var b=tk(a),", "var b="+tkFn+"(a),")
		sDefRepl = strings.ReplaceAll(sDefRepl, "(0,H.", "(0,"+react+".")
		sCallRepl := fmt.Sprintf(
			`%s=%s({left:!%s||%s||(%s||%s&&%s)&&!%s?void 0:{isOpen:%s,setOpen:%s},right:!(%s&&%s&&%s)||%s&&%s?void 0:{isOpen:%s,setOpen:%s}})`,
			submatchGroup(content, callIdx, 1), submatchGroup(content, callIdx, 2),
			submatchGroup(content, callIdx, 3), submatchGroup(content, callIdx, 4),
			submatchGroup(content, callIdx, 5), submatchGroup(content, callIdx, 10), submatchGroup(content, callIdx, 12), submatchGroup(content, callIdx, 6),
			submatchGroup(content, callIdx, 6), submatchGroup(content, callIdx, 7),
			submatchGroup(content, callIdx, 3), submatchGroup(content, callIdx, 8), submatchGroup(content, callIdx, 9),
			submatchGroup(content, callIdx, 11), submatchGroup(content, callIdx, 6),
			submatchGroup(content, callIdx, 12), submatchGroup(content, callIdx, 13),
		)
		sBdRepl := submatchGroup(content, bdIdx, 1) + `"data-testid":"side-panel-popover-backdrop",` + submatchGroup(content, bdIdx, 2)
		type sp struct {
			s, e int
			r    string
		}
		spans := []sp{{defIdx[0], defIdx[1], sDefRepl}, {callIdx[0], callIdx[1], sCallRepl}, {bdIdx[0], bdIdx[1], sBdRepl}}
		for i := 1; i < len(spans); i++ {
			for j := i; j > 0 && spans[j].s > spans[j-1].s; j-- {
				spans[j], spans[j-1] = spans[j-1], spans[j]
			}
		}
		for _, x := range spans {
			content = content[:x.s] + x.r + content[x.e:]
		}
		fmt.Println("[web-patch] Successfully patched Desktop Mode full-screen horizontal swipe (structural __agDesktopSwipePatch)")
		return content, true
	}
	fmt.Fprintf(os.Stderr, "[web-patch] WARNING: Desktop swipe patterns did not match in main.js (def=%v, call=%v, bd=%v)\n",
		defIdx != nil, callIdx != nil, bdIdx != nil)
	return content, false
}

// PatchSettingsMenuSwipe (23/26) enables horizontal swipe gesture and testids for Settings navigation drawer (vBd).
func PatchSettingsMenuSwipe(content string) (string, bool) {
	if strings.Contains(content, "__agSettingsMenuSwipePatch") {
		fmt.Println("[web-patch] Settings menu swipe patch already present in main.js")
		return content, false
	}

	dtcTarget := `function vBd(){var a=Fl(XD),b=Fl(YD),c=Fl(ZD),d=Fl(aE),f=JSON.stringify([a,b,c,d]),[g,h]=(0,H.useState)(null);` +
		`a=g===f;b=Ezd();c=chrome.i18n.getMessage("4443708753465469855");return H.createElement(H.Fragment,null,` +
		`H.createElement("div",{className:"h-12 w-full bg-background flex items-center px-16 shrink-0 z-20"},` +
		`H.createElement("div",{className:"flex items-center gap-1.5 select-none"},` +
		"b.map((k,l,m)=>H.createElement(H.Fragment,{key:`${l}-${k}`}," +
		"H.createElement(\"span\",{className:\"text-sm font-medium text-muted-foreground\"},\nk)," +
		`l<m.length-1&&H.createElement(Ix,{name:"chevron_right",size:14,className:"text-muted-foreground/60 shrink-0"}))))),` +
		`H.createElement("button",{onClick:()=>{h(f)},className:"absolute top-2 left-4 z-30 p-1.5 rounded-md hover:bg-muted text-muted-foreground hover:text-foreground transition-colors","aria-label":c},` +
		`H.createElement(Ix,{name:"menu",size:20})),` +
		`a&&H.createElement(H.Fragment,null,` +
		"H.createElement(\"div\",{className:\"absolute inset-0 bg-black/45 z-40 transition-opacity animate-in fade-in\",onClick:()=>\n{h(null)}})," +
		`H.createElement("div",{className:"surface-opaque absolute left-0 top-0 bottom-0 w-[240px] bg-sidebar z-50 shadow-2xl flex flex-col animate-in slide-in-from-left duration-200"},` +
		`H.createElement("div",{className:"flex justify-end items-center px-4 py-2"},` +
		`H.createElement("button",{onClick:()=>{h(null)},className:"p-1 rounded hover:bg-muted text-muted-foreground hover:text-foreground"},` +
		`H.createElement(Ix,{name:"close",size:16}))),` +
		"H.createElement(\"div\",{className:\"flex-1 overflow-hidden min-h-0\"},\nH.createElement(uBd,null)))))};"

	dtcRepl := `function vBd(){/*__agSettingsMenuSwipePatch*/var a=Fl(XD),b=Fl(YD),c=Fl(ZD),d=Fl(aE),f=JSON.stringify([a,b,c,d]),[g,h]=(0,H.useState)(null);` +
		`a=g===f;b=Ezd();c=chrome.i18n.getMessage("4443708753465469855");` +
		`var _hr=(0,H.useRef)(null),_sr=(0,H.useRef)({open:a,key:f});_sr.current={open:a,key:f};` +
		`(0,H.useEffect)(()=>{var _root=_hr.current?.parentElement;if(!_root)return;` +
		`var _cl=null,_tm=null,` +
		`_ct=()=>{_tm!==null&&(clearTimeout(_tm),_tm=null)},` +
		`_rst=()=>{_ct();_cl?.();_cl=null},` +
		`_onS=k=>{if(window.__agTouchGestures&&window.__agTouchGestures.installed)return;_rst();if(!k.touches||k.touches.length!==1)return;` +
		`var l=k.touches[0],n=l.target??k.target;n instanceof Element||(n=n?.parentElement);` +
		`if(!(n instanceof Element&&_root.contains(n)))return;` +
		`var _rc=_root.getBoundingClientRect();if(_rc.width<=0)return;` +
		`var _onBtn=!!n.closest('[data-testid="open-settings-menu-btn"],[aria-label="Open settings menu"]');` +
		`if(!_onBtn&&(l.clientX<_rc.left+24||l.clientX>_rc.right-24))return;` +
		`if(n.closest('input, textarea, select, [contenteditable]:not([contenteditable="false"]), [role="textbox"], [role="slider"]'))return;` +
		`var _doc=_root.ownerDocument;` +
		`if(_doc&&_doc.querySelector('.agy-picker-backdrop,.agy-remote-backdrop,.agy-ga-backdrop,.agy-cat-backdrop,.agy-ai-backdrop,[role="alertdialog"][data-state="open"],[role="alertdialog"][data-open],[role="menu"][data-open],[data-radix-popper-content-wrapper],[data-bottom-sheet-popup]'))return;` +
		`var q=_sr.current.open,r=q?"left":"right",t=q?-1:1,` +
		`v=_doc?.defaultView??window,w=performance.now(),` +
		`x=l.clientX,y=l.clientY,z=x,A=0,B=0,C=!1,D=!1,E=[{x,time:w}],` +
		`G=R=>{for(let S=0;S<R.length;S++){let T=R[S];if(T.identifier===l.identifier)return T}},` +
		`I=()=>{var R=(z-x)*t;if(R>=64&&B-R<=24)return!0;if(A!==t)return!1;` +
		`for(var S=performance.now();E.length>1&&S-E[0].time>120;)E.shift();` +
		`var T=E[0];S-=T.time;T=(z-T.x)*t;return R>=48&&T>=48&&S>=16&&T/S>=.5},` +
		`J=()=>{_sr.current.open===q&&h(q?null:_sr.current.key)},` +
		`K=()=>{D=!0;_tm=null;J()},` +
		`L=R=>{var S=performance.now(),T=R-z;T!==0&&(A=T>0?1:-1);z=R;` +
		`E.length===1&&Math.abs(R-x)<=22&&(E[0].time=Math.max(E[0].time,S-16));` +
		`for(E.push({x:R,time:S});E.length>2&&S-E[0].time>120;)E.shift();B=Math.max(B,(R-x)*t)},` +
		`N=R=>{var S=R.touches.length===1?G(R.touches):void 0;if(S)if(D)R.cancelable&&R.preventDefault();` +
		`else{if(!C){var T=S.clientX-x,V=S.clientY-y;` +
		`if(Math.hypot(T,V)<11){performance.now()-w>450&&_rst();return}` +
		`if(performance.now()-w>450||Math.abs(T)<=1.5*Math.abs(V)||(T<0?"left":"right")!==r||R.defaultPrevented){_rst();return}` +
		`var _blk=!1;` +
		`if(!_onBtn)a:{for(T=n;T&&T!==_root;T=T.parentElement){var W=v.getComputedStyle(T);` +
		`if(W.touchAction!=="auto"&&W.touchAction!=="manipulation"&&!/pan-(x|left|right)/.test(W.touchAction)){_blk=!0;break a}` +
		`if(T instanceof HTMLElement&&(W.overflowX==="auto"||W.overflowX==="scroll")){V=T.scrollWidth-T.clientWidth;` +
		`var X=W.direction==="rtl";W=X?-V:0;X=X?0:V;` +
		`if(V>1&&(r==="left"?T.scrollLeft<X-1:T.scrollLeft>W+1)){_blk=!0;break a}}}}` +
		`if(_blk){_rst();return}C=!0}` +
		`R.cancelable&&R.preventDefault();L(S.clientX);R=(z-x)*t;` +
		`R>=64&&B-R<=24?_tm===null&&(_tm=setTimeout(K,220)):_ct()}else _rst()},` +
		`O=R=>{if(!G(R.touches)&&(_rst(),!D&&C)){var S=G(R.changedTouches);` +
		`!S&&R.changedTouches.length>0||(S&&(S.clientX-z)*t>0&&L(S.clientX),I()&&J())}},` +
		`P=R=>{G(R.touches)||_rst()},Q=()=>{D||_rst()};` +
		`v.addEventListener("touchmove",N,{passive:!1});v.addEventListener("touchend",O);` +
		`v.addEventListener("touchcancel",P);v.addEventListener("contextmenu",Q,!0);` +
		`_cl=()=>{v.removeEventListener("touchmove",N);v.removeEventListener("touchend",O);` +
		`v.removeEventListener("touchcancel",P);v.removeEventListener("contextmenu",Q,!0)}};` +
		`_root.addEventListener("touchstart",_onS,{capture:!0,passive:!0});` +
		`return()=>{_rst();_root.removeEventListener("touchstart",_onS,{capture:!0})}},[]);` +
		`return H.createElement(H.Fragment,null,` +
		`H.createElement("div",{ref:_hr,className:"h-12 w-full bg-background flex items-center px-16 shrink-0 z-20"},` +
		`H.createElement("div",{className:"flex items-center gap-1.5 select-none"},` +
		"b.map((k,l,m)=>H.createElement(H.Fragment,{key:`${l}-${k}`}," +
		"H.createElement(\"span\",{className:\"text-sm font-medium text-muted-foreground\"},\nk)," +
		`l<m.length-1&&H.createElement(Ix,{name:"chevron_right",size:14,className:"text-muted-foreground/60 shrink-0"}))))),` +
		`H.createElement("button",{"data-testid":"open-settings-menu-btn",onClick:()=>{h(f)},className:"absolute top-2 left-4 z-30 p-1.5 rounded-md hover:bg-muted text-muted-foreground hover:text-foreground transition-colors","aria-label":c},` +
		`H.createElement(Ix,{name:"menu",size:20})),` +
		`a&&H.createElement(H.Fragment,null,` +
		"H.createElement(\"div\",{\"data-testid\":\"settings-menu-backdrop\",className:\"absolute inset-0 bg-black/45 z-40 transition-opacity animate-in fade-in\",onClick:()=>\n{h(null)}})," +
		`H.createElement("div",{"data-testid":"settings-menu-drawer",className:"surface-opaque absolute left-0 top-0 bottom-0 w-[240px] bg-sidebar z-50 shadow-2xl flex flex-col animate-in slide-in-from-left duration-200"},` +
		`H.createElement("div",{className:"flex justify-end items-center px-4 py-2"},` +
		`H.createElement("button",{onClick:()=>{h(null)},className:"p-1 rounded hover:bg-muted text-muted-foreground hover:text-foreground"},` +
		`H.createElement(Ix,{name:"close",size:16}))),` +
		"H.createElement(\"div\",{className:\"flex-1 overflow-hidden min-h-0\"},\nH.createElement(uBd,null)))))};"

	dtcTargetV243 := `function b1c(){var a=Ml($E),b=Ml(aF),c=Ml(bF),d=Ml(dF),f=JSON.stringify([a,b,c,d]),[g,h]=(0,I.useState)(null);` +
		`a=g===f;b=nYc();c=chrome.i18n.getMessage("4443708753465469855");return I.createElement(I.Fragment,null,` +
		`I.createElement("div",{className:"h-12 w-full bg-background flex items-center px-16 shrink-0 z-20"},` +
		`I.createElement("div",{className:"flex items-center gap-1.5 select-none","data-testid":"settings-fullscreen-breadcrumbs"},` +
		"b.map((k,l,m)=>I.createElement(I.Fragment,{key:`${l}-${k}`}," +
		"I.createElement(\"span\",\n{className:\"text-sm font-medium text-muted-foreground\"},k)," +
		`l<m.length-1&&I.createElement(dy,{name:"chevron_right",size:14,className:"text-muted-foreground/60 shrink-0"}))))),` +
		`I.createElement("button",{onClick:()=>{h(f)},className:"absolute top-2 left-4 z-30 p-1.5 rounded-md hover:bg-muted text-muted-foreground hover:text-foreground transition-colors","aria-label":c},` +
		`I.createElement(dy,{name:"menu",size:20})),` +
		`a&&I.createElement(I.Fragment,null,` +
		"I.createElement(\"div\",{className:\"absolute inset-0 bg-black/45 z-40 transition-opacity animate-in fade-in\",\nonClick:()=>{h(null)}})," +
		`I.createElement("div",{className:"surface-opaque absolute left-0 top-0 bottom-0 w-[240px] bg-sidebar z-50 shadow-2xl flex flex-col animate-in slide-in-from-left duration-200"},` +
		`I.createElement("div",{className:"flex justify-end items-center px-4 py-2"},` +
		`I.createElement("button",{onClick:()=>{h(null)},className:"p-1 rounded hover:bg-muted text-muted-foreground hover:text-foreground"},` +
		`I.createElement(dy,{name:"close",size:16}))),` +
		"I.createElement(\"div\",{className:\"flex-1 overflow-hidden min-h-0\"},\nI.createElement(a1c,null)))))};"

	dtcReplV243 := strings.ReplaceAll(dtcRepl, "function vBd()", "function b1c()")
	dtcReplV243 = strings.ReplaceAll(dtcReplV243, "Fl(XD),b=Fl(YD),c=Fl(ZD),d=Fl(aE)", "Ml($E),b=Ml(aF),c=Ml(bF),d=Ml(dF)")
	dtcReplV243 = strings.ReplaceAll(dtcReplV243, "b=Ezd();", "b=nYc();")
	dtcReplV243 = strings.ReplaceAll(dtcReplV243, "H.createElement", "I.createElement")
	dtcReplV243 = strings.ReplaceAll(dtcReplV243, "H.Fragment", "I.Fragment")
	dtcReplV243 = strings.ReplaceAll(dtcReplV243, "(0,H.", "(0,I.")
	dtcReplV243 = strings.ReplaceAll(dtcReplV243, "I.createElement(Ix,", "I.createElement(dy,")
	dtcReplV243 = strings.ReplaceAll(dtcReplV243, "I.createElement(uBd,null)", "I.createElement(a1c,null)")

	if strings.Contains(content, dtcTarget) {
		content = strings.Replace(content, dtcTarget, dtcRepl, 1)
		fmt.Println("[web-patch] Successfully patched Settings menu drawer swipe (__agSettingsMenuSwipePatch)")
		return content, true
	}
	if strings.Contains(content, dtcTargetV243) {
		content = strings.Replace(content, dtcTargetV243, dtcReplV243, 1)
		fmt.Println("[web-patch] Successfully patched Settings menu drawer swipe (v2.43.0 __agSettingsMenuSwipePatch)")
		return content, true
	}
	// Structural regex fallback (immune to minifier identifier renames / newlines)
	if idx := reSettingsMenuDef.FindStringSubmatchIndex(content); idx != nil {
		fn := submatchGroup(content, idx, 1)
		sel := submatchGroup(content, idx, 2)
		s1 := submatchGroup(content, idx, 3)
		s2 := submatchGroup(content, idx, 4)
		s3 := submatchGroup(content, idx, 5)
		s4 := submatchGroup(content, idx, 6)
		reactHook := submatchGroup(content, idx, 7)
		crumbFn := submatchGroup(content, idx, 8)
		reactEl := submatchGroup(content, idx, 9)
		iconComp := submatchGroup(content, idx, 10)
		drawerComp := submatchGroup(content, idx, 11)
		hasCrumbsTid := strings.Contains(content[idx[0]:idx[1]], `"data-testid":"settings-fullscreen-breadcrumbs"`)
		sRepl := strings.ReplaceAll(dtcRepl, "function vBd()", "function "+fn+"()")
		sRepl = strings.ReplaceAll(sRepl, "Fl(XD),b=Fl(YD),c=Fl(ZD),d=Fl(aE)", fmt.Sprintf("%s(%s),b=%s(%s),c=%s(%s),d=%s(%s)", sel, s1, sel, s2, sel, s3, sel, s4))
		sRepl = strings.ReplaceAll(sRepl, "b=Ezd();", "b="+crumbFn+"();")
		sRepl = strings.ReplaceAll(sRepl, "H.createElement", reactEl+".createElement")
		sRepl = strings.ReplaceAll(sRepl, "H.Fragment", reactEl+".Fragment")
		sRepl = strings.ReplaceAll(sRepl, "(0,H.", "(0,"+reactHook+".")
		sRepl = strings.ReplaceAll(sRepl, reactEl+".createElement(Ix,", reactEl+".createElement("+iconComp+",")
		sRepl = strings.ReplaceAll(sRepl, reactEl+".createElement(uBd,null)", reactEl+".createElement("+drawerComp+",null)")
		if hasCrumbsTid {
			sRepl = strings.Replace(sRepl, `{className:"flex items-center gap-1.5 select-none"}`, `{className:"flex items-center gap-1.5 select-none","data-testid":"settings-fullscreen-breadcrumbs"}`, 1)
		}
		content = content[:idx[0]] + sRepl + content[idx[1]:]
		fmt.Println("[web-patch] Successfully patched Settings menu drawer swipe (structural __agSettingsMenuSwipePatch)")
		return content, true
	}
	fmt.Fprintln(os.Stderr, "[web-patch] WARNING: Settings menu pattern did not match in main.js")
	return content, false
}

// PatchTerminalMobile (24/26) guards xterm/PTY resize against degenerate widths and hooks mobile clipboard copy.
func PatchTerminalMobile(content string) (string, bool) {
	if strings.Contains(content, "__agTerminalMobilePatch") {
		fmt.Println("[web-patch] Terminal mobile patch already present in main.js")
		return content, false
	}

	modified := false

	if idx := reTermAutoResize.FindStringSubmatchIndex(content); idx != nil {
		a := submatchGroup(content, idx, 1)
		b := submatchGroup(content, idx, 2)
		c := submatchGroup(content, idx, 3)
		react := submatchGroup(content, idx, 4)
		d := submatchGroup(content, idx, 5)
		addonCls := submatchGroup(content, idx, 6)
		fitFn := submatchGroup(content, idx, 9)
		resizeRepl := fmt.Sprintf(
			`useAutoResize(%s,%s,%s){(0,%s.useEffect)(()=>{if(%s&&%s){/*__agTerminalMobilePatch*/var %s=new %s;%s.loadAddon(%s);`+
				`var _fit=()=>{try{if(!%s.isConnected)return;var _r=%s.getBoundingClientRect();`+
				`if(!_r||_r.width<80||_r.height<32)return;`+
				`var _cs=window.getComputedStyle?window.getComputedStyle(%s):null;`+
				`if(_cs&&(_cs.display==="none"||_cs.visibility==="hidden"))return;`+
				`var _h=%s(%s);if(!_h||!%s._terminal||isNaN(_h.cols)||isNaN(_h.rows)||_h.cols<10||_h.rows<2)return;`+
				`(%s._terminal.rows!==_h.rows||%s._terminal.cols!==_h.cols)&&`+
				`(%s._terminal._core._renderService.clear(),%s._terminal.resize(_h.cols,_h.rows));`+
				`%s.cols>=10&&%s.rows>=2&&%s(%s.cols,%s.rows)}catch(_){}},`+
				`_raf=0,_sched=()=>{_raf||(typeof requestAnimationFrame==="function"?_raf=requestAnimationFrame(()=>{_raf=0;_fit()}):_fit())};`+
				`var f=new ResizeObserver(g=>{g&&g.length!==0&&_fit()});f.observe(%s);_sched();`+
				`try{document.fonts&&document.fonts.ready&&document.fonts.ready.then(_sched)}catch(_){}`+
				`try{window.__agTerminalMobile&&typeof window.__agTerminalMobile.registerTerminal==="function"&&window.__agTerminalMobile.registerTerminal(%s,%s,%s,_sched)}catch(_){}`+
				`return()=>{if(_raf&&typeof cancelAnimationFrame==="function")cancelAnimationFrame(_raf);`+
				`try{window.__agTerminalMobile&&typeof window.__agTerminalMobile.unregisterTerminal==="function"&&window.__agTerminalMobile.unregisterTerminal(%s)}catch(_){}`+
				`f.disconnect();%s.dispose()}}},[%s,%s,%s])}`,
			a, b, c, react, a, b, d, addonCls, a, d,
			b, b, b, fitFn, d, d, d, d, d, d,
			a, a, c, a, a, b, a, b, c, a, d, a, b, c,
		)
		content = content[:idx[0]] + resizeRepl + content[idx[1]:]
		modified = true
	} else {
		fmt.Fprintln(os.Stderr, "[web-patch] WARNING: useAutoResize pattern did not match in main.js")
	}

	ptyResizeTarget := `async resize(a,b){var c=e,d=e;try{if(!this.isDisposed&&(this.pendingResize={cols:a,rows:b},!this.resizeInFlight)){`
	ptyResizeRepl := `async resize(a,b){var c=e,d=e;try{if(!this.isDisposed&&a>=10&&b>=2&&(this.pendingResize={cols:a,rows:b},!this.resizeInFlight)){`
	if strings.Contains(content, ptyResizeTarget) {
		content = strings.Replace(content, ptyResizeTarget, ptyResizeRepl, 1)
		modified = true
	} else {
		fmt.Fprintln(os.Stderr, "[web-patch] WARNING: grb.resize pattern did not match in main.js")
	}

	copyTarget := "navigator.clipboard.writeText(a.getSelection()).catch(c=>\n{console.warn(\"Failed to copy text to clipboard:\",c)})"
	copyRepl := `(window.__agTerminalMobile&&typeof window.__agTerminalMobile.copyText==="function"` +
		`?Promise.resolve(window.__agTerminalMobile.copyText(a.getSelection()))` +
		":navigator.clipboard.writeText(a.getSelection())).catch(c=>\n{console.warn(\"Failed to copy text to clipboard:\",c)})"
	if strings.Contains(content, copyTarget) {
		content = strings.Replace(content, copyTarget, copyRepl, 1)
		modified = true
	} else {
		fmt.Fprintln(os.Stderr, "[web-patch] WARNING: useTerminalCopyPaste pattern did not match in main.js")
	}

	if modified {
		fmt.Println("[web-patch] Successfully patched Terminal mobile resize & copy hooks (__agTerminalMobilePatch)")
	}
	return content, modified
}

// PatchContextQuotaIndicator (25/26) makes the Context and Quota indicator reliably render
// and open on touch/narrow viewports in both Google OAuth and BYOK modes.
func PatchContextQuotaIndicator(content string) (string, bool) {
	if strings.Contains(content, "__agContextIndicatorPatch") {
		fmt.Println("[web-patch] Context & quota indicator patch already present in main.js")
		return content, false
	}

	jydTargetV2431 := `function Z8d(a){a=yJ(a);return Ml(a,{selector:U8d,equalityFn:V8d})};`
	jydReplV2431 := `function Z8d(a){/*__agContextIndicatorPatch*/var b=(0,I.useContext)(xJ),c=(0,I.useCallback)(f=>b?b.listen(a,f):CGb,[b,a]),d=(0,I.useCallback)(()=>(b?b.peek(a):void 0)??EGb,[b,a]);return Ml((0,I.useSyncExternalStore)(c,d),{selector:U8d,equalityFn:V8d})};`
	ehdTargetV2431 := `contextUsageIndicator:seb&&d?I.createElement(a9d,{conversationId:d}):void 0,`
	ehdReplV2431 := `contextUsageIndicator:seb?I.createElement(a9d,{conversationId:d,currentModelConfig:typeof Ba!=="undefined"?Ba:void 0,quotaScope:typeof Da!=="undefined"?Da:void 0}):void 0,`
	lydTargetV2431 := `function a9d({conversationId:a}){var b=Z8d(a),c=AE();a=HX(a);c=c?a:void 0;a=wk().get("inputComponent")?.showModelUsage===!0;` +
		`var [d,f]=(0,I.useState)(!1),g=Y8d(),h=(0,I.useCallback)(p=>{p&&g();f(p)},[g]);if(!b)return null;` +
		`var k=Math.round(b.usedFraction*100),l=String(k),m=b.usedFraction>=.8,n=chrome.i18n.getMessage("4258947925331040149",[l]);` +
		`l=chrome.i18n.getMessage("3770515900952177614",[l]);return I.createElement(xU,{open:d,onOpenChange:h,placement:"top-end"},` +
		"I.createElement(yU,{asChild:!0},I.createElement(WI,\n{variant:\"ghost\",size:\"icon-lg\"," +
		`"data-testid":"context-usage-indicator","aria-label":b.compactedSinceLastCall?n:l,` +
		`className:sj("rounded-full",m?"text-warning":"text-muted-foreground")},` +
		`I.createElement(b9d,{fraction:b.usedFraction}))),I.createElement(zU,{className:"w-80 !p-0",scrollable:!0,"data-testid":"context-usage-popover"},` +
		"I.createElement(c9d,{summary:b,percent:k}),a&&I.createElement(d9d,{quotaScope:c})))}\n" +
		`function d9d({quotaScope:a}){return YBd(a)?null:I.createElement("div",{className:"border-t border-border px-1 py-2"},I.createElement(AX.Provider,{value:a},I.createElement(fPc,null)))}`
	lydReplV2431 := `function a9d({conversationId:a,currentModelConfig:_mc,quotaScope:_qs}){` +
		`var _cid=a,b=Z8d(a),c=AE();` +
		`var _bs=HX(a);c=_qs!==void 0?_qs:(c?_bs:void 0);` +
		`a=wk().get("inputComponent")?.showModelUsage===!0;` +
		`var [d,f]=(0,I.useState)(!1),g=Y8d(),h=(0,I.useCallback)(p=>{p&&g();f(p)},[g]);` +
		`var _isMobSheet=CM(),` +
		`_agByokOnly=typeof window!=="undefined"&&!window.__APP_CONFIG__?.isRemoteControl&&typeof window.__agIsByokOnlyMode==="function"&&window.__agIsByokOnlyMode()===!0,` +
		`_isLocalHf=!!(_mc&&((typeof _mc.modelId==="string"&&(_mc.modelId.indexOf("agy-byok::local-huggingface::")===0||/^(?:models\/)?local-huggingface::/.test(_mc.modelId)))||(typeof _mc.label==="string"&&/^(?:models\/)?local-huggingface::/.test(_mc.label))||(_agByokOnly&&typeof window.__agIsLocalHfModel==="function"&&window.__agIsLocalHfModel(_mc.label,_mc.modelId)))),` +
		`_isByok=!!(_mc&&((typeof _mc.modelId==="string"&&(_mc.modelId.indexOf("agy-byok::")===0||/^(?:models\/)?(?:prof_[A-Za-z0-9_-]+|local-huggingface)::/.test(_mc.modelId)||_mc.modelId==="byok-setup-required"))||(typeof _mc.label==="string"&&(/^(?:models\/)?(?:prof_[A-Za-z0-9_-]+|local-huggingface)::/.test(_mc.label)||_mc.label==="byok-setup-required"))||` +
		byokValueRangeJS("_mc") +
		`||_agByokOnly)),` +
		`_frac=b?b.usedFraction:0,k=b?Math.round(b.usedFraction*100):0,l=String(k),m=!!(b&&b.usedFraction>=.8),` +
		`n=chrome.i18n.getMessage("4258947925331040149",[l]),_l2=chrome.i18n.getMessage("3770515900952177614",[l]),` +
		`_aria=b?(b.compactedSinceLastCall?n:_l2):"Context window and model quota";` +
		`if(typeof window!=="undefined"&&_mc&&typeof _mc.modelId==="string"){window.__agActiveModelId=_mc.modelId;if(_cid)(window.__agConvModelIds=window.__agConvModelIds||{})[_cid]=_mc.modelId}` +
		`return I.createElement(xU,{open:d,onOpenChange:h,placement:"top-end"},` +
		`I.createElement(yU,{asChild:!0},I.createElement(WI,{type:"button",variant:"ghost",size:"icon-lg",` +
		`"data-testid":"context-usage-indicator","aria-label":_aria,` +
		`className:sj("rounded-full agy-ctx-indicator-btn",m?"text-warning":"text-muted-foreground")},` +
		`I.createElement(b9d,{fraction:_frac}))),` +
		`I.createElement(zU,{className:"w-80 max-w-[calc(100vw-16px)] !p-0 agy-ctx-popover",scrollable:!0,finalFocus:!1,"data-testid":"context-usage-popover"},` +
		`b?I.createElement(c9d,{summary:b,percent:k}):` +
		`I.createElement("div",{className:"flex flex-col gap-2 p-3 text-sm","data-testid":"context-usage-panel"},` +
		`I.createElement("div",{className:"font-medium text-muted-foreground"},"Context Window"),` +
		`I.createElement("div",{className:"flex items-center justify-between text-foreground tabular-nums"},` +
		`I.createElement("span",null,"0% used")," ",` +
		`I.createElement("span",{className:"text-muted-foreground"},"Waiting for first response")),` +
		`I.createElement("div",{className:"flex h-1.5 w-full overflow-hidden rounded-full bg-muted",role:"img","aria-label":"0% of the context window used"})),` +
		`_isByok&&I.createElement("div",{className:"px-3 pb-2"},` +
		`I.createElement("div",{"data-testid":"context-usage-byok-note"},` +
		`I.createElement("span",null,_isLocalHf?"Local":"Custom API Key"),` +
		`I.createElement("span",{className:"agy-ctx-byok-model"},typeof _agFmtModel==="function"?_agFmtModel(_mc.label,_mc):(_mc.label||(_isLocalHf?"Local":"BYOK"))))),` +
		"a&&I.createElement(d9d,{quotaScope:c,isMobSheet:_isMobSheet})))}" + "\n" +
		`function d9d({quotaScope:a,isMobSheet:_ms}){return YBd(a)?null:I.createElement("div",{className:"border-t border-border px-1 py-2"},_ms&&I.createElement("div",{"data-testid":"context-quota-mobile-header",className:"px-2 pb-1 text-sm font-medium text-muted-foreground"},"Model Quota"),I.createElement(AX.Provider,{value:a},I.createElement(fPc,null)))}`
	atTargetV2431 := `function xU({open:a,defaultOpen:b=!1,onOpenChange:c,onOpenChangeComplete:d,placement:f="bottom-start",matchTriggerWidth:g=!1,children:h,openOnMouseDown:k=!1,modal:l,disableMobileSheet:m=!1}){var [n,p]=I.useState(b),q=a!==void 0,r=q?a:n,t=CM()&&!m,`
	atReplV2431 := `function xU({open:a,defaultOpen:b=!1,onOpenChange:c,onOpenChangeComplete:d,placement:f="bottom-start",matchTriggerWidth:g=!1,children:h,openOnMouseDown:k=!1,modal:l,disableMobileSheet:m=!1}){var [n,p]=I.useState(b),q=a!==void 0,r=q?a:n,_agNarrowPop=typeof window!=="undefined"&&window.innerWidth<640,t=(CM()||_agNarrowPop)&&!m,`
	vweTargetV2431 := "b?.store(\"contextUsageIndicatorEnabled\",\nString(c)),f(await d(W7(a,{contextUsageIndicatorEnabled:c})))"
	vweReplV2431 := "b?.store(\"contextUsageIndicatorEnabled\",\nString(c));try{f(await d(W7(a,{contextUsageIndicatorEnabled:c})))}catch(_){f()}"

	if strings.Contains(content, jydTargetV2431) && strings.Contains(content, ehdTargetV2431) &&
		strings.Contains(content, lydTargetV2431) && strings.Contains(content, atTargetV2431) &&
		strings.Contains(content, vweTargetV2431) {
		content = strings.Replace(content, jydTargetV2431, jydReplV2431, 1)
		content = strings.Replace(content, ehdTargetV2431, ehdReplV2431, 1)
		content = strings.Replace(content, lydTargetV2431, lydReplV2431, 1)
		content = strings.Replace(content, atTargetV2431, atReplV2431, 1)
		content = strings.Replace(content, vweTargetV2431, vweReplV2431, 1)
		fmt.Println("[web-patch] Successfully patched Context & quota indicator (v2.43.1 __agContextIndicatorPatch)")
		return content, true
	}

	jydTargetV243 := `function X8d(a){a=zJ(a);return Nl(a,{selector:S8d,equalityFn:T8d})};`
	jydReplV243 := `function X8d(a){/*__agContextIndicatorPatch*/var b=(0,I.useContext)(yJ),c=(0,I.useCallback)(f=>b?b.listen(a,f):zGb,[b,a]),d=(0,I.useCallback)(()=>(b?b.peek(a):void 0)??BGb,[b,a]);return Nl((0,I.useSyncExternalStore)(c,d),{selector:S8d,equalityFn:T8d})};`
	ehdTargetV243 := `contextUsageIndicator:seb&&d?I.createElement(Z8d,{conversationId:d}):void 0,`
	ehdReplV243 := `contextUsageIndicator:seb?I.createElement(Z8d,{conversationId:d,currentModelConfig:typeof Ba!=="undefined"?Ba:void 0,quotaScope:typeof Da!=="undefined"?Da:void 0}):void 0,`
	lydTargetV243 := `function Z8d({conversationId:a}){var b=X8d(a),c=BE();a=HX(a);c=c?a:void 0;a=wk().get("inputComponent")?.showModelUsage===!0;` +
		`var [d,f]=(0,I.useState)(!1),g=W8d(),h=(0,I.useCallback)(p=>{p&&g();f(p)},[g]);if(!b)return null;` +
		`var k=Math.round(b.usedFraction*100),l=String(k),m=b.usedFraction>=.8,n=chrome.i18n.getMessage("4258947925331040149",[l]);` +
		`l=chrome.i18n.getMessage("3770515900952177614",[l]);return I.createElement(yU,{open:d,onOpenChange:h,placement:"top-end"},` +
		"I.createElement(zU,{asChild:!0},I.createElement(XI,\n{variant:\"ghost\",size:\"icon-lg\"," +
		`"data-testid":"context-usage-indicator","aria-label":b.compactedSinceLastCall?n:l,` +
		`className:sj("rounded-full",m?"text-warning":"text-muted-foreground")},` +
		`I.createElement($8d,{fraction:b.usedFraction}))),I.createElement(AU,{className:"w-80 !p-0",scrollable:!0,"data-testid":"context-usage-popover"},` +
		"I.createElement(a9d,{summary:b,percent:k}),a&&I.createElement(b9d,{quotaScope:c})))}\n" +
		`function b9d({quotaScope:a}){return WBd(a)?null:I.createElement("div",{className:"border-t border-border px-1 py-2"},I.createElement(AX.Provider,{value:a},I.createElement(dPc,null)))}`
	lydReplV243 := `function Z8d({conversationId:a,currentModelConfig:_mc,quotaScope:_qs}){` +
		`var _cid=a,b=X8d(a),c=BE();` +
		`var _bs=HX(a);c=_qs!==void 0?_qs:(c?_bs:void 0);` +
		`a=wk().get("inputComponent")?.showModelUsage===!0;` +
		`var [d,f]=(0,I.useState)(!1),g=W8d(),h=(0,I.useCallback)(p=>{p&&g();f(p)},[g]);` +
		`var _isMobSheet=DM(),` +
		`_agByokOnly=typeof window!=="undefined"&&!window.__APP_CONFIG__?.isRemoteControl&&typeof window.__agIsByokOnlyMode==="function"&&window.__agIsByokOnlyMode()===!0,` +
		`_isLocalHf=!!(_mc&&((typeof _mc.modelId==="string"&&(_mc.modelId.indexOf("agy-byok::local-huggingface::")===0||/^(?:models\/)?local-huggingface::/.test(_mc.modelId)))||(typeof _mc.label==="string"&&/^(?:models\/)?local-huggingface::/.test(_mc.label))||(_agByokOnly&&typeof window.__agIsLocalHfModel==="function"&&window.__agIsLocalHfModel(_mc.label,_mc.modelId)))),` +
		`_isByok=!!(_mc&&((typeof _mc.modelId==="string"&&(_mc.modelId.indexOf("agy-byok::")===0||/^(?:models\/)?(?:prof_[A-Za-z0-9_-]+|local-huggingface)::/.test(_mc.modelId)||_mc.modelId==="byok-setup-required"))||(typeof _mc.label==="string"&&(/^(?:models\/)?(?:prof_[A-Za-z0-9_-]+|local-huggingface)::/.test(_mc.label)||_mc.label==="byok-setup-required"))||` +
		byokValueRangeJS("_mc") +
		`||_agByokOnly)),` +
		`_frac=b?b.usedFraction:0,k=b?Math.round(b.usedFraction*100):0,l=String(k),m=!!(b&&b.usedFraction>=.8),` +
		`n=chrome.i18n.getMessage("4258947925331040149",[l]),_l2=chrome.i18n.getMessage("3770515900952177614",[l]),` +
		`_aria=b?(b.compactedSinceLastCall?n:_l2):"Context window and model quota";` +
		`if(typeof window!=="undefined"&&_mc&&typeof _mc.modelId==="string"){window.__agActiveModelId=_mc.modelId;if(_cid)(window.__agConvModelIds=window.__agConvModelIds||{})[_cid]=_mc.modelId}` +
		`return I.createElement(yU,{open:d,onOpenChange:h,placement:"top-end"},` +
		`I.createElement(zU,{asChild:!0},I.createElement(XI,{type:"button",variant:"ghost",size:"icon-lg",` +
		`"data-testid":"context-usage-indicator","aria-label":_aria,` +
		`className:sj("rounded-full agy-ctx-indicator-btn",m?"text-warning":"text-muted-foreground")},` +
		`I.createElement($8d,{fraction:_frac}))),` +
		`I.createElement(AU,{className:"w-80 max-w-[calc(100vw-16px)] !p-0 agy-ctx-popover",scrollable:!0,finalFocus:!1,"data-testid":"context-usage-popover"},` +
		`b?I.createElement(a9d,{summary:b,percent:k}):` +
		`I.createElement("div",{className:"flex flex-col gap-2 p-3 text-sm","data-testid":"context-usage-panel"},` +
		`I.createElement("div",{className:"font-medium text-muted-foreground"},"Context Window"),` +
		`I.createElement("div",{className:"flex items-center justify-between text-foreground tabular-nums"},` +
		`I.createElement("span",null,"0% used")," ",` +
		`I.createElement("span",{className:"text-muted-foreground"},"Waiting for first response")),` +
		`I.createElement("div",{className:"flex h-1.5 w-full overflow-hidden rounded-full bg-muted",role:"img","aria-label":"0% of the context window used"})),` +
		`_isByok&&I.createElement("div",{className:"px-3 pb-2"},` +
		`I.createElement("div",{"data-testid":"context-usage-byok-note"},` +
		`I.createElement("span",null,_isLocalHf?"Local":"Custom API Key"),` +
		`I.createElement("span",{className:"agy-ctx-byok-model"},typeof _agFmtModel==="function"?_agFmtModel(_mc.label,_mc):(_mc.label||(_isLocalHf?"Local":"BYOK"))))),` +
		"a&&I.createElement(b9d,{quotaScope:c,isMobSheet:_isMobSheet})))}\n" +
		`function b9d({quotaScope:a,isMobSheet:_ms}){return WBd(a)?null:I.createElement("div",{className:"border-t border-border px-1 py-2"},_ms&&I.createElement("div",{"data-testid":"context-quota-mobile-header",className:"px-2 pb-1 text-sm font-medium text-muted-foreground"},"Model Quota"),I.createElement(AX.Provider,{value:a},I.createElement(dPc,null)))}`
	atTargetV243 := `function yU({open:a,defaultOpen:b=!1,onOpenChange:c,onOpenChangeComplete:d,placement:f="bottom-start",matchTriggerWidth:g=!1,children:h,openOnMouseDown:k=!1,modal:l,disableMobileSheet:m=!1}){var [n,p]=I.useState(b),q=a!==void 0,r=q?a:n,t=DM()&&!m,`
	atReplV243 := `function yU({open:a,defaultOpen:b=!1,onOpenChange:c,onOpenChangeComplete:d,placement:f="bottom-start",matchTriggerWidth:g=!1,children:h,openOnMouseDown:k=!1,modal:l,disableMobileSheet:m=!1}){var [n,p]=I.useState(b),q=a!==void 0,r=q?a:n,_agNarrowPop=typeof window!=="undefined"&&window.innerWidth<640,t=(DM()||_agNarrowPop)&&!m,`
	vweTargetV243 := "b?.store(\"contextUsageIndicatorEnabled\",\nString(c)),f(await d(W7(a,{contextUsageIndicatorEnabled:c})))"
	vweReplV243 := "b?.store(\"contextUsageIndicatorEnabled\",\nString(c));try{f(await d(W7(a,{contextUsageIndicatorEnabled:c})))}catch(_){f()}"

	if strings.Contains(content, jydTargetV243) && strings.Contains(content, ehdTargetV243) &&
		strings.Contains(content, lydTargetV243) && strings.Contains(content, atTargetV243) &&
		strings.Contains(content, vweTargetV243) {
		content = strings.Replace(content, jydTargetV243, jydReplV243, 1)
		content = strings.Replace(content, ehdTargetV243, ehdReplV243, 1)
		content = strings.Replace(content, lydTargetV243, lydReplV243, 1)
		content = strings.Replace(content, atTargetV243, atReplV243, 1)
		content = strings.Replace(content, vweTargetV243, vweReplV243, 1)
		fmt.Println("[web-patch] Successfully patched Context & quota indicator (v2.43.0 __agContextIndicatorPatch)")
		return content, true
	}

	jydTarget := `function K8d(a){a=VI(a);return Gl(a,{selector:F8d,equalityFn:G8d})};`
	jydRepl := `function K8d(a){/*__agContextIndicatorPatch*/var b=WI(a);return Gl(b??TI,{selector:F8d,equalityFn:G8d})};`

	ehdTarget := `contextUsageIndicator:xcb&&d?H.createElement(P8d,{conversationId:d}):void 0,`
	ehdRepl := `contextUsageIndicator:xcb?H.createElement(P8d,{conversationId:d,currentModelConfig:Ba,quotaScope:Da}):void 0,`

	lydTarget := `function P8d({conversationId:a}){var b=K8d(a),c=sI();a=y_(a);c=c?a:void 0;a=qk().get("inputComponent")?.showModelUsage===!0;` +
		`var [d,f]=(0,H.useState)(!1),g=J8d(),h=(0,H.useCallback)(p=>{p&&g();f(p)},[g]);if(!b)return null;` +
		`var k=Math.round(b.usedFraction*100),l=String(k),m=b.usedFraction>=.8,n=chrome.i18n.getMessage("4258947925331040149",[l]);` +
		`l=chrome.i18n.getMessage("3770515900952177614",[l]);return H.createElement(DQ,{open:d,onOpenChange:h,placement:"top-end"},` +
		"H.createElement(JQ,{asChild:!0},H.createElement(TH,\n{variant:\"ghost\",size:\"icon-lg\"," +
		`"data-testid":"context-usage-indicator","aria-label":b.compactedSinceLastCall?n:l,` +
		`className:yj("rounded-full",m?"text-warning":"text-muted-foreground")},` +
		`H.createElement(Q8d,{fraction:b.usedFraction}))),H.createElement(KQ,{className:"w-80 !p-0",scrollable:!0,"data-testid":"context-usage-popover"},` +
		"H.createElement(R8d,{summary:b,percent:k}),a&&H.createElement(S8d,{quotaScope:c})))}\n" +
		`function S8d({quotaScope:a}){return N8d(a)?null:H.createElement("div",{className:"border-t border-border px-1 py-2"},H.createElement(o2.Provider,{value:a},H.createElement(Nud,null)))}`

	lydRepl := `function P8d({conversationId:a,currentModelConfig:_mc,quotaScope:_qs}){` +
		`var _cid=a,b=K8d(a),c=sI();` +
		`var _bs=y_(a);c=_qs!==void 0?_qs:(c?_bs:void 0);` +
		`a=qk().get("inputComponent")?.showModelUsage===!0;` +
		`var [d,f]=(0,H.useState)(!1),g=J8d(),h=(0,H.useCallback)(p=>{p&&g();f(p)},[g]);` +
		`var _agNarrowCtx=Kfc()<2,_isMobSheet=VL()||(_agNarrowCtx&&UL()),` +
		`_agByokOnly=typeof window!=="undefined"&&!window.__APP_CONFIG__?.isRemoteControl&&typeof window.__agIsByokOnlyMode==="function"&&window.__agIsByokOnlyMode()===!0,` +
		`_isLocalHf=!!(_mc&&((typeof _mc.modelId==="string"&&(_mc.modelId.indexOf("agy-byok::local-huggingface::")===0||/^(?:models\/)?local-huggingface::/.test(_mc.modelId)))||(typeof _mc.label==="string"&&/^(?:models\/)?local-huggingface::/.test(_mc.label))||(_agByokOnly&&typeof window.__agIsLocalHfModel==="function"&&window.__agIsLocalHfModel(_mc.label,_mc.modelId)))),` +
		`_isByok=!!(_mc&&((typeof _mc.modelId==="string"&&(_mc.modelId.indexOf("agy-byok::")===0||/^(?:models\/)?(?:prof_[A-Za-z0-9_-]+|local-huggingface)::/.test(_mc.modelId)||_mc.modelId==="byok-setup-required"))||(typeof _mc.label==="string"&&(/^(?:models\/)?(?:prof_[A-Za-z0-9_-]+|local-huggingface)::/.test(_mc.label)||_mc.label==="byok-setup-required"))||` +
		byokValueRangeJS("_mc") +
		`||_agByokOnly)),` +
		`_frac=b?b.usedFraction:0,k=b?Math.round(b.usedFraction*100):0,l=String(k),m=!!(b&&b.usedFraction>=.8),` +
		`n=chrome.i18n.getMessage("4258947925331040149",[l]),_l2=chrome.i18n.getMessage("3770515900952177614",[l]),` +
		`_aria=b?(b.compactedSinceLastCall?n:_l2):"Context window and model quota";` +
		`if(typeof window!=="undefined"&&_mc&&typeof _mc.modelId==="string"){window.__agActiveModelId=_mc.modelId;if(_cid)(window.__agConvModelIds=window.__agConvModelIds||{})[_cid]=_mc.modelId}` +
		`return H.createElement(DQ,{open:d,onOpenChange:h,placement:"top-end"},` +
		`H.createElement(JQ,{asChild:!0},H.createElement(TH,{type:"button",variant:"ghost",size:"icon-lg",` +
		`"data-testid":"context-usage-indicator","aria-label":_aria,` +
		`className:yj("rounded-full agy-ctx-indicator-btn",m?"text-warning":"text-muted-foreground")},` +
		`H.createElement(Q8d,{fraction:_frac}))),` +
		`H.createElement(KQ,{className:"w-80 max-w-[calc(100vw-16px)] !p-0 agy-ctx-popover",scrollable:!0,finalFocus:!1,"data-testid":"context-usage-popover"},` +
		`b?H.createElement(R8d,{summary:b,percent:k}):` +
		`H.createElement("div",{className:"flex flex-col gap-2 p-3 text-sm","data-testid":"context-usage-panel"},` +
		`H.createElement("div",{className:"font-medium text-muted-foreground"},"Context Window"),` +
		`H.createElement("div",{className:"flex items-center justify-between text-foreground tabular-nums"},` +
		`H.createElement("span",null,"0% used")," ",` +
		`H.createElement("span",{className:"text-muted-foreground"},"Waiting for first response")),` +
		`H.createElement("div",{className:"flex h-1.5 w-full overflow-hidden rounded-full bg-muted",role:"img","aria-label":"0% of the context window used"})),` +
		`_isByok&&H.createElement("div",{className:"px-3 pb-2"},` +
		`H.createElement("div",{"data-testid":"context-usage-byok-note"},` +
		`H.createElement("span",null,_isLocalHf?"Local":"Custom API Key"),` +
		`H.createElement("span",{className:"agy-ctx-byok-model"},_agFmtModel(_mc.label,_mc)||(_isLocalHf?"Local":"BYOK")))),` +
		"a&&H.createElement(S8d,{quotaScope:c,isMobSheet:_isMobSheet})))}\n" +
		`function S8d({quotaScope:a,isMobSheet:_ms}){return N8d(a)?null:H.createElement("div",{className:"border-t border-border px-1 py-2"},_ms&&H.createElement("div",{"data-testid":"context-quota-mobile-header",className:"px-2 pb-1 text-sm font-medium text-muted-foreground"},"Model Quota"),H.createElement(o2.Provider,{value:a},H.createElement(Nud,null)))}`

	atTarget := `function DQ({open:a,defaultOpen:b=!1,onOpenChange:c,onOpenChangeComplete:d,placement:f="bottom-start",matchTriggerWidth:g=!1,children:h,openOnMouseDown:k=!1,modal:l,disableMobileSheet:m=!1}){var [n,p]=H.useState(b),q=a!==void 0,r=q?a:n,t=VL()&&!m,`
	atRepl := `function DQ({open:a,defaultOpen:b=!1,onOpenChange:c,onOpenChangeComplete:d,placement:f="bottom-start",matchTriggerWidth:g=!1,children:h,openOnMouseDown:k=!1,modal:l,disableMobileSheet:m=!1}){var [n,p]=H.useState(b),q=a!==void 0,r=q?a:n,_agNarrowPop=Kfc()<2,t=(VL()||(_agNarrowPop&&UL()))&&!m,`

	vweTarget := `b?.store("contextUsageIndicatorEnabled",String(c)),f(await d(H9(a,{contextUsageIndicatorEnabled:c})))`
	vweRepl := `b?.store("contextUsageIndicatorEnabled",String(c));try{f(await d(H9(a,{contextUsageIndicatorEnabled:c})))}catch(_){f()}`

	if strings.Contains(content, jydTarget) && strings.Contains(content, ehdTarget) &&
		strings.Contains(content, lydTarget) && strings.Contains(content, atTarget) &&
		strings.Contains(content, vweTarget) {
		content = strings.Replace(content, jydTarget, jydRepl, 1)
		content = strings.Replace(content, ehdTarget, ehdRepl, 1)
		content = strings.Replace(content, lydTarget, lydRepl, 1)
		content = strings.Replace(content, atTarget, atRepl, 1)
		content = strings.Replace(content, vweTarget, vweRepl, 1)
		fmt.Println("[web-patch] Successfully patched Context & quota indicator (__agContextIndicatorPatch)")
		return content, true
	}

	// Structural regex fallback for future Antigravity versions
	jydIdx := reCtxIndicatorJyd.FindStringSubmatchIndex(content)
	ehdIdx := reCtxIndicatorEhd.FindStringSubmatchIndex(content)
	lydIdx := reCtxIndicatorLyd.FindStringSubmatchIndex(content)
	atIdx := reCtxIndicatorAt.FindStringSubmatchIndex(content)
	vweIdx := reCtxIndicatorVwe.FindStringSubmatchIndex(content)
	if jydIdx != nil && ehdIdx != nil && lydIdx != nil && atIdx != nil && vweIdx != nil {
		// Derive sibling optional-provider helper (WI/AJ) & fallback atom (TI/yJ) adjacent to K8d/X8d.
		jFn := submatchGroup(content, jydIdx, 1)
		jUse := submatchGroup(content, jydIdx, 2)
		jSel := submatchGroup(content, jydIdx, 3)
		jSelector := submatchGroup(content, jydIdx, 4)
		jEq := submatchGroup(content, jydIdx, 5)
		jOpt := jUse
		jFallback := ""
		if m := regexp.MustCompile(`function\s+([A-Za-z0-9_$]+)\(a\)\{return\s+([A-Za-z0-9_$]+)\.get\(a\)\}`).FindStringSubmatch(content[maxInt(0, jydIdx[0]-600):jydIdx[0]]); m != nil {
			jOpt = m[1]
		}
		if m := regexp.MustCompile(`var\s+([A-Za-z0-9_$]+)=` + regexp.QuoteMeta(jSel) + `\(`).FindStringSubmatch(content[maxInt(0, jydIdx[0]-1200):jydIdx[0]]); m != nil {
			jFallback = m[1]
		}
		jRepl := fmt.Sprintf(`function %s(a){/*__agContextIndicatorPatch*/var b=%s(a),_agEmpty={getState:()=>void 0,onDidChange:()=>({dispose:()=>{}}),dispose:()=>{}};return %s(b&&typeof b.getState==="function"?b:(%s&&typeof %s.getState==="function"?%s:_agEmpty),{selector:%s,equalityFn:%s})};`,
			jFn, jOpt, jSel,
			func() string {
				if jFallback != "" {
					return jFallback
				}
				return "null"
			}(),
			func() string {
				if jFallback != "" {
					return jFallback
				}
				return "null"
			}(),
			func() string {
				if jFallback != "" {
					return jFallback
				}
				return "_agEmpty"
			}(),
			jSelector, jEq)
		eRepl := fmt.Sprintf(`contextUsageIndicator:%s?%s.createElement(%s,{conversationId:%s,currentModelConfig:typeof Ba!=="undefined"?Ba:void 0,quotaScope:typeof Da!=="undefined"?Da:void 0}):void 0,`,
			submatchGroup(content, ehdIdx, 1), submatchGroup(content, ehdIdx, 3), submatchGroup(content, ehdIdx, 4), submatchGroup(content, ehdIdx, 2))
		lP := submatchGroup(content, lydIdx, 1)
		lK := submatchGroup(content, lydIdx, 2)
		lSI := submatchGroup(content, lydIdx, 3)
		lBS := submatchGroup(content, lydIdx, 4)
		lQK := submatchGroup(content, lydIdx, 5)
		lR := submatchGroup(content, lydIdx, 6)
		lJ := submatchGroup(content, lydIdx, 7)
		lDQ := submatchGroup(content, lydIdx, 8)
		lJQ := submatchGroup(content, lydIdx, 9)
		lTH := submatchGroup(content, lydIdx, 10)
		lSJ := submatchGroup(content, lydIdx, 11)
		lQ := submatchGroup(content, lydIdx, 12)
		lKQ := submatchGroup(content, lydIdx, 13)
		lRd := submatchGroup(content, lydIdx, 14)
		lS := submatchGroup(content, lydIdx, 15)
		lN := submatchGroup(content, lydIdx, 16)
		lO2 := submatchGroup(content, lydIdx, 17)
		lNud := submatchGroup(content, lydIdx, 18)
		lIsMob := submatchGroup(content, atIdx, 3)
		lRepl := fmt.Sprintf(
			`function %s({conversationId:a,currentModelConfig:_mc,quotaScope:_qs}){`+
				`var _cid=a,b=%s(a),c=%s();var _bs=%s(a);c=_qs!==void 0?_qs:(c?_bs:void 0);a=%s().get("inputComponent")?.showModelUsage===!0;`+
				`var [d,f]=(0,%s.useState)(!1),g=%s(),h=(0,%s.useCallback)(p=>{p&&g();f(p)},[g]);`+
				`var _isMobSheet=%s(),_agByokOnly=typeof window!=="undefined"&&!window.__APP_CONFIG__?.isRemoteControl&&typeof window.__agIsByokOnlyMode==="function"&&window.__agIsByokOnlyMode()===!0,`+
				`_isLocalHf=!!(_mc&&((typeof _mc.modelId==="string"&&(_mc.modelId.indexOf("agy-byok::local-huggingface::")===0||/^(?:models\/)?local-huggingface::/.test(_mc.modelId)))||(typeof _mc.label==="string"&&/^(?:models\/)?local-huggingface::/.test(_mc.label))||(_agByokOnly&&typeof window.__agIsLocalHfModel==="function"&&window.__agIsLocalHfModel(_mc.label,_mc.modelId)))),`+
				`_isByok=!!(_mc&&((typeof _mc.modelId==="string"&&(_mc.modelId.indexOf("agy-byok::")===0||/^(?:models\/)?(?:prof_[A-Za-z0-9_-]+|local-huggingface)::/.test(_mc.modelId)||_mc.modelId==="byok-setup-required"))||(typeof _mc.label==="string"&&(/^(?:models\/)?(?:prof_[A-Za-z0-9_-]+|local-huggingface)::/.test(_mc.label)||_mc.label==="byok-setup-required"))||`+byokValueRangeJS("_mc")+`||_agByokOnly)),`+
				`_frac=b?b.usedFraction:0,k=b?Math.round(b.usedFraction*100):0,l=String(k),m=!!(b&&b.usedFraction>=.8),`+
				`n=chrome.i18n.getMessage("4258947925331040149",[l]),_l2=chrome.i18n.getMessage("3770515900952177614",[l]),_aria=b?(b.compactedSinceLastCall?n:_l2):"Context window and model quota";`+
				`if(typeof window!=="undefined"&&_mc&&typeof _mc.modelId==="string"){window.__agActiveModelId=_mc.modelId;if(_cid)(window.__agConvModelIds=window.__agConvModelIds||{})[_cid]=_mc.modelId}`+
				`return %s.createElement(%s,{open:d,onOpenChange:h,placement:"top-end"},`+
				`%s.createElement(%s,{asChild:!0},%s.createElement(%s,{type:"button",variant:"ghost",size:"icon-lg","data-testid":"context-usage-indicator","aria-label":_aria,className:%s("rounded-full agy-ctx-indicator-btn",m?"text-warning":"text-muted-foreground")},%s.createElement(%s,{fraction:_frac}))),`+
				`%s.createElement(%s,{className:"w-80 max-w-[calc(100vw-16px)] !p-0 agy-ctx-popover",scrollable:!0,finalFocus:!1,"data-testid":"context-usage-popover"},`+
				`b?%s.createElement(%s,{summary:b,percent:k}):%s.createElement("div",{className:"flex flex-col gap-2 p-3 text-sm","data-testid":"context-usage-panel"},%s.createElement("div",{className:"font-medium text-muted-foreground"},"Context Window"),%s.createElement("div",{className:"flex items-center justify-between text-foreground tabular-nums"},%s.createElement("span",null,"0%% used")," ",%s.createElement("span",{className:"text-muted-foreground"},"Waiting for first response")),%s.createElement("div",{className:"flex h-1.5 w-full overflow-hidden rounded-full bg-muted",role:"img","aria-label":"0%% of the context window used"})),`+
				`_isByok&&%s.createElement("div",{className:"px-3 pb-2"},%s.createElement("div",{"data-testid":"context-usage-byok-note"},%s.createElement("span",null,_isLocalHf?"Local":"Custom API Key"),%s.createElement("span",{className:"agy-ctx-byok-model"},typeof _agFmtModel==="function"?_agFmtModel(_mc.label,_mc):(_mc.label||(_isLocalHf?"Local":"BYOK"))))),`+
				`a&&%s.createElement(%s,{quotaScope:c,isMobSheet:_isMobSheet})))}`+"\n"+
				`function %s({quotaScope:a,isMobSheet:_ms}){return %s(a)?null:%s.createElement("div",{className:"border-t border-border px-1 py-2"},_ms&&%s.createElement("div",{"data-testid":"context-quota-mobile-header",className:"px-2 pb-1 text-sm font-medium text-muted-foreground"},"Model Quota"),%s.createElement(%s.Provider,{value:a},%s.createElement(%s,null)))}`,
			lP, lK, lSI, lBS, lQK, lR, lJ, lR, lIsMob,
			lR, lDQ, lR, lJQ, lR, lTH, lSJ, lR, lQ,
			lR, lKQ, lR, lRd, lR, lR, lR, lR, lR, lR,
			lR, lR, lR, lR, lR, lS,
			lS, lN, lR, lR, lR, lO2, lR, lNud,
		)
		atRepl := fmt.Sprintf(
			`function %s({open:a,defaultOpen:b=!1,onOpenChange:c,onOpenChangeComplete:d,placement:f="bottom-start",matchTriggerWidth:g=!1,children:h,openOnMouseDown:k=!1,modal:l,disableMobileSheet:m=!1}){var [n,p]=%s.useState(b),q=a!==void 0,r=q?a:n,_agNarrowPop=typeof window!=="undefined"&&window.innerWidth<640,t=(%s()||_agNarrowPop)&&!m,`,
			submatchGroup(content, atIdx, 1), submatchGroup(content, atIdx, 2), submatchGroup(content, atIdx, 3),
		)
		vweRepl := submatchGroup(content, vweIdx, 1) + `;try{` + submatchGroup(content, vweIdx, 2) + `}catch(_){f()}`
		type sp struct {
			s, e int
			r    string
		}
		spans := []sp{
			{jydIdx[0], jydIdx[1], jRepl},
			{ehdIdx[0], ehdIdx[1], eRepl},
			{lydIdx[0], lydIdx[1], lRepl},
			{atIdx[0], atIdx[1], atRepl},
			{vweIdx[0], vweIdx[1], vweRepl},
		}
		for i := 1; i < len(spans); i++ {
			for j := i; j > 0 && spans[j].s > spans[j-1].s; j-- {
				spans[j], spans[j-1] = spans[j-1], spans[j]
			}
		}
		for _, x := range spans {
			content = content[:x.s] + x.r + content[x.e:]
		}
		fmt.Println("[web-patch] Successfully patched Context & quota indicator (structural __agContextIndicatorPatch)")
		return content, true
	}

	fmt.Fprintf(os.Stderr,
		"[web-patch] WARNING: Context & quota indicator patterns did not match (jyd=%v, ehd=%v, lyd=%v, at=%v, vwe=%v)\n",
		jydIdx != nil, ehdIdx != nil, lydIdx != nil, atIdx != nil, vweIdx != nil,
	)
	return content, false
}

// PatchAgentNotifications (26/26) enables desktop-style native Android agent notifications.
func PatchAgentNotifications(content string) (string, bool) {
	if strings.Contains(content, "__agAgentNotificationsPatch") {
		fmt.Println("[web-patch] Agent notifications patch already present in main.js")
		return content, false
	}

	uaeSendTarget := `else if(typeof document==="undefined"||!document.hasFocus()){try{var g=new Notification(a.title,{body:a.body,silent:f,tag:a.id})}`
	uaeSendRepl := `else if(/*__agAgentNotificationsPatch*/window.__agAgentNotifications?.shouldShowNotification?window.__agAgentNotifications.shouldShowNotification(a):(typeof document==="undefined"||!document.hasFocus()||!!window.__agAgentNotifications?.shouldAllowForegroundNotification?.(a))){try{var g=new Notification(a.title,{body:a.body,silent:f,tag:a.id,data:a.payload})}`

	dnbFinishIdx := reNotifDnbFinish.FindStringSubmatchIndex(content)
	uaeClearIdx := reNotifUaeClear.FindStringSubmatchIndex(content)
	dgbInviewIdx := reNotifDgbInview.FindStringSubmatchIndex(content)
	routerNavIdx := reNotifRouterNav.FindStringSubmatchIndex(content)
	eaeSoundIdx := reNotifEaeSound.FindStringSubmatchIndex(content)

	notifSettingsTarget := `notificationsSettings:{feature:!1,applyAll:[{runtimeGating:{customFlag:"enable-notifications-settings"},feature:!0}]}`
	notifSettingsRepl := `notificationsSettings:{feature:!0,applyAll:[{runtimeGating:{customFlag:"enable-notifications-settings"},feature:!0}]}`

	if strings.Contains(content, uaeSendTarget) && dnbFinishIdx != nil &&
		uaeClearIdx != nil && dgbInviewIdx != nil &&
		routerNavIdx != nil && strings.Contains(content, notifSettingsTarget) &&
		eaeSoundIdx != nil {

		dnbRepl := submatchGroup(content, dnbFinishIdx, 1) +
			`(window.__agAgentNotifications?.isHostForeground?window.__agAgentNotifications.isHostForeground():(typeof document!=="undefined"&&document.visibilityState==="visible"&&document.hasFocus()))||` +
			submatchGroup(content, dnbFinishIdx, 2)
		uaeRepl := submatchGroup(content, uaeClearIdx, 1) +
			`(` + submatchGroup(content, uaeClearIdx, 3) + `,window.__agAgentNotifications?.clearForConversation?.(` + submatchGroup(content, uaeClearIdx, 2) + `))}`
		dgbRepl := submatchGroup(content, dgbInviewIdx, 1) +
			`window.__agAgentNotifications?.isHostForeground?window.__agAgentNotifications.isHostForeground():` +
			submatchGroup(content, dgbInviewIdx, 4) + submatchGroup(content, dgbInviewIdx, 5)

		rOrig := content[routerNavIdx[0]:routerNavIdx[1]]
		navFn := ""
		switch {
		case strings.Contains(rOrig, "h5=p=new Vza({routeTree:SEe,"):
			navFn = "WEe"
		case strings.Contains(rOrig, "N4=p=new lAa({routeTree:MLe,"):
			navFn = "QLe"
		case strings.Contains(rOrig, "N4=p=new oAa({routeTree:OLe,"):
			navFn = "SLe"
		default:
			if m := regexp.MustCompile(`function\s+([A-Za-z0-9_$]+)\([^)]*\)\{[^}]{0,220}navigate\(`).FindStringSubmatch(content[routerNavIdx[1]:minInt(len(content), routerNavIdx[1]+1200)]); m != nil {
				navFn = m[1]
			}
		}
		rRepl := rOrig + `;window.__agAgentNotifications?.registerNavigator?.()`
		if navFn != "" {
			rRepl = rOrig + fmt.Sprintf(`;window.__agAgentNotifications?.registerNavigator?.(%s)`, navFn)
		}

		eFn := submatchGroup(content, eaeSoundIdx, 1)
		eArg := submatchGroup(content, eaeSoundIdx, 2)
		eCond := submatchGroup(content, eaeSoundIdx, 3)
		eRepl := fmt.Sprintf(
			`function %s(%s){return(!!window.__agAgentNotifications?.hasNativeBridge?.()||%s)&&(%s?.getEnableSoundsForSpecialEvents()??!1)}`,
			eFn, eArg, eCond, eArg,
		)

		type spanRepl struct {
			start, end int
			repl       string
		}
		spans := []spanRepl{
			{dnbFinishIdx[0], dnbFinishIdx[1], dnbRepl},
			{uaeClearIdx[0], uaeClearIdx[1], uaeRepl},
			{dgbInviewIdx[0], dgbInviewIdx[1], dgbRepl},
			{routerNavIdx[0], routerNavIdx[1], rRepl},
			{eaeSoundIdx[0], eaeSoundIdx[1], eRepl},
		}
		for i := 1; i < len(spans); i++ {
			for j := i; j > 0 && spans[j].start > spans[j-1].start; j-- {
				spans[j], spans[j-1] = spans[j-1], spans[j]
			}
		}
		for _, sp := range spans {
			content = content[:sp.start] + sp.repl + content[sp.end:]
		}
		content = strings.Replace(content, uaeSendTarget, uaeSendRepl, 1)
		content = strings.Replace(content, notifSettingsTarget, notifSettingsRepl, 1)
		fmt.Println("[web-patch] Successfully patched Agent notifications (__agAgentNotificationsPatch)")
		return content, true
	}

	fmt.Fprintf(os.Stderr,
		"[web-patch] WARNING: Agent notifications patterns did not match (uae_send=%v, dnb_finish=%v, uae_clear=%v, dgb_inview=%v, router_nav=%v, notif_settings=%v, eae_sound=%v)\n",
		strings.Contains(content, uaeSendTarget),
		dnbFinishIdx != nil,
		uaeClearIdx != nil,
		dgbInviewIdx != nil,
		routerNavIdx != nil,
		strings.Contains(content, notifSettingsTarget),
		eaeSoundIdx != nil,
	)
	return content, false
}

// PatchDefaultPreferences sets first-open Web UI fallback defaults to System theme
// (THEME_MODE_INHERIT = 3) and 12px font size so fresh installs never flash Dark/14px
// before userConfig arrives or when user preferences are unset.
func PatchDefaultPreferences(content string) (string, bool) {
	if strings.Contains(content, "__agDefaultPrefsPatch") {
		fmt.Println("[web-patch] Default preferences patch already present in main.js")
		return content, false
	}

	modified := false
	replaceFirstRe := func(re *regexp.Regexp, repl string) {
		if loc := re.FindStringIndex(content); loc != nil {
			sub := re.ReplaceAllString(content[loc[0]:loc[1]], repl)
			content = content[:loc[0]] + sub + content[loc[1]:]
			modified = true
		}
	}
	replaceFirstBr := func(re *BackrefRegexp, fn func(string, []int) string) {
		if idx := re.FindStringSubmatchIndex(content); idx != nil {
			content = content[:idx[0]] + fn(content, idx) + content[idx[1]:]
			modified = true
		}
	}

	replaceFirstBr(reDefPrefTheme, func(s string, idx []int) string {
		return submatchGroup(s, idx, 1) + `/*__agDefaultPrefsPatch*/` + submatchGroup(s, idx, 3) + `3}`
	})
	replaceFirstRe(reDefPrefFontInit, `${1}=1,${2}=12;`)
	replaceFirstBr(reDefPrefFontFn, func(s string, idx []int) string {
		return submatchGroup(s, idx, 1) + `12;`
	})
	replaceFirstRe(reDefPrefUlFont, `${1}12${2}`)
	replaceFirstRe(reDefPrefExtFont, `${1}12,`)
	replaceFirstBr(reDefPrefKgfFont, func(s string, idx []int) string {
		return submatchGroup(s, idx, 1) + `12}`
	})

	if modified && !strings.Contains(content, "__agDefaultPrefsPatch") {
		content = "/*__agDefaultPrefsPatch*/" + content
	}
	if modified {
		fmt.Println("[web-patch] Successfully patched default System theme & 12px font size (__agDefaultPrefsPatch)")
	}
	return content, modified
}

// Paragrav 3D-faceted wing emblem paths (painter's-algorithm nested layers
// prevent sub-pixel anti-aliasing seams between adjacent facets).
// The wing path spans x=[4.98, 19.92] (w=14.94) and y=[2.40, 21.60] (h=19.19),
// optically centered at (12, 12). Tightening the viewBox from "0 0 24 24" to
// "1.6 1.6 20.8 20.8" removes excessive outer whitespace (+15.4% glyph boost)
// while retaining ~0.80 units (~3.9%) of safe anti-aliasing margin on top/bottom.
const (
	paragravLogoViewBox    = `1.6 1.6 20.8 20.8`
	paragravLogoPath       = `M5.29,3.26C5.20,2.99 5.30,2.70 5.52,2.53C5.74,2.37 6.05,2.36 6.28,2.51L19.47,11.16C19.75,11.35 19.92,11.66 19.92,12.00C19.92,12.34 19.75,12.65 19.47,12.84L6.28,21.49C6.05,21.64 5.74,21.63 5.52,21.47C5.30,21.30 5.20,21.01 5.29,20.74L7.18,14.63L5.28,12.73C4.88,12.33 4.88,11.67 5.28,11.27L7.18,9.37Z`
	paragravLogoMidBotPath = `M7.18,9.37L19.92,12.00C19.92,12.34 19.75,12.65 19.47,12.84L6.28,21.49C6.05,21.64 5.74,21.63 5.52,21.47C5.30,21.30 5.20,21.01 5.29,20.74L7.18,14.63L5.28,12.73C4.88,12.33 4.88,11.67 5.28,11.27Z`
	paragravLogoBotPath    = `M7.18,14.63L19.92,12.00C19.92,12.34 19.75,12.65 19.47,12.84L6.28,21.49C6.05,21.64 5.74,21.63 5.52,21.47C5.30,21.30 5.20,21.01 5.29,20.74Z`
)

// PatchParagravBranding (post-patch branding pass) rebrands visible product titles,
// safe UI display strings, and upstream Antigravity SVG brand marks (Ay, u8a, B8a)
// in generated/main.js to Paragrav after all upstream patches run, preserving JS
// identifiers, upstream .mp3 filenames, quota tier comparisons, and MCP protocol handshakes.
func PatchParagravBranding(content string) (string, bool) {
	if strings.Contains(content, "__agParagravBrandPatch") &&
		strings.Contains(content, `antigravity-app`) &&
		strings.Contains(content, `Android.reloadApp`) &&
		!strings.Contains(content, "M144.248 149.062") &&
		!strings.Contains(content, "M175.277 181.636") &&
		!strings.Contains(content, "clip0_6153_71") &&
		strings.Contains(content, paragravLogoPath) &&
		strings.Count(content, `viewBox:"`+paragravLogoViewBox+`"`) >= 3 {
		fmt.Println("[web-patch] Paragrav UI branding pass already present in main.js")
		return content, false
	}

	modified := false

	// 1. Product short/long display name resolver (drives document.title, header, settings, onboarding, notifications).
	// Upstream web/main.js match anchor:
	if idx := reBrandPge.FindStringSubmatchIndex(content); idx != nil {
		fn := submatchGroup(content, idx, 1)
		getFn := submatchGroup(content, idx, 2)
		arg := submatchGroup(content, idx, 3)
		repl := fmt.Sprintf(
			`function %s(){/*__agParagravBrandPatch*/var _p=%s();if(/^antigravity(?:-app)?$/i.test(_p))return"Paragrav";if(/^antigravity-cli$/i.test(_p))return"Paragrav CLI";return _p.split("-").map(%s=>%s.toLowerCase()==="cli"?"CLI":%s.charAt(0).toUpperCase()+%s.slice(1)).join(" ")}`,
			fn, getFn, arg, arg, arg, arg,
		)
		content = content[:idx[0]] + repl + content[idx[1]:]
		modified = true
	} else {
		pgePrev := `function JXe(){/*__agParagravBrandPatch*/var _p=FXe();if(/^antigravity$/i.test(_p))return"Paragrav";if(/^antigravity-cli$/i.test(_p))return"Paragrav CLI";return _p.split("-").map(a=>a.toLowerCase()==="cli"?"CLI":a.charAt(0).toUpperCase()+a.slice(1)).join(" ")}`
		pgeRepl := `function JXe(){/*__agParagravBrandPatch*/var _p=FXe();if(/^antigravity(?:-app)?$/i.test(_p))return"Paragrav";if(/^antigravity-cli$/i.test(_p))return"Paragrav CLI";return _p.split("-").map(a=>a.toLowerCase()==="cli"?"CLI":a.charAt(0).toUpperCase()+a.slice(1)).join(" ")}`
		if strings.Contains(content, pgePrev) {
			content = strings.Replace(content, pgePrev, pgeRepl, 1)
			modified = true
		}
	}

	// 1b. Route auth session-generation reloadWindow through native Android.reloadApp so
	// switching Google accounts never drops __APP_CONFIG__ or __AG_NATIVE_BRIDGE_TOKEN__.
	reloadTarget := `d?.reloadWindow??(()=>{typeof window!=="undefined"&&window.location.reload()})`
	reloadRepl := `d?.reloadWindow??(()=>{if(typeof window!=="undefined"){try{if(window.Android&&typeof window.Android.reloadApp==="function"&&window.__AG_NATIVE_BRIDGE_TOKEN__&&window.Android.reloadApp(window.__AG_NATIVE_BRIDGE_TOKEN__))return}catch{}window.location.reload()}})`
	if strings.Contains(content, reloadTarget) {
		content = strings.Replace(content, reloadTarget, reloadRepl, 1)
		modified = true
	}

	// 2. Targeted upstream web/main.js UI display literal match anchors -> Paragrav.
	// Deliberately leaves Antigravity Starter Quota, onAntigravityReady, MCP clientInfo (RUd),
	// antigravityActionRequired.mp3, and antigravityCascadeDone.mp3 untouched.
	uiLiteralPairs := [][2]string{
		{`KC("app.name","Antigravity")`, `KC("app.name","Paragrav")`},
		{`KC("app.description","Google Antigravity - Experience liftoff")`, `KC("app.description","Paragrav - Experience liftoff")`},
		{`productNameShort:b.product?.nameShort??"Antigravity"`, `productNameShort:b.product?.nameShort??"Paragrav"`},
		{`productName:b.product?.nameShort??"Antigravity"`, `productName:b.product?.nameShort??"Paragrav"`},
		{`b.startsWith("antigravity")?"Antigravity"`, `b.startsWith("antigravity")?"Paragrav"`},
		{`c=a==="agent"?c?"Jetski":"Antigravity"`, `c=a==="agent"?c?"Jetski":"Paragrav"`},
		{`I.appName="Antigravity"`, `I.appName="Paragrav"`},
		{`label:"Extension (Antigravity IDE)"`, `label:"Extension (Paragrav IDE)"`},
		{`"Browser tools are not available in the Antigravity Android desktop app."`, `"Browser tools are not available in the Paragrav Android desktop app."`},
		{`"Browser tools are disabled in the Antigravity Android desktop app."`, `"Browser tools are disabled in the Paragrav Android desktop app."`},
	}
	for _, pair := range uiLiteralPairs {
		if strings.Contains(content, pair[0]) {
			content = strings.ReplaceAll(content, pair[0], pair[1])
			modified = true
		}
	}

	// 3. Monochrome/theme-tinted AntigravityIcon -> 3-facet Paragrav wing emblem.
	if idx := reBrandMono.FindStringSubmatchIndex(content); idx != nil {
		comp := submatchGroup(content, idx, 1)
		sz := submatchGroup(content, idx, 2)
		rest := submatchGroup(content, idx, 3)
		react := submatchGroup(content, idx, 4)
		repl := fmt.Sprintf(
			`var %s=({size:%s,...%s})=>%s.createElement("svg",{viewBox:"%s",fill:"none",xmlns:"http://www.w3.org/2000/svg",width:%s,height:%s,...%s},%s.createElement("path",{d:"%s",fill:"currentColor",fillOpacity:"0.42"}),%s.createElement("path",{d:"%s",fill:"currentColor",fillOpacity:"0.46"}),%s.createElement("path",{d:"%s",fill:"currentColor",fillOpacity:"0.88"}));`,
			comp, sz, rest, react, paragravLogoViewBox, sz, sz, rest,
			react, paragravLogoPath, react, paragravLogoMidBotPath, react, paragravLogoBotPath,
		)
		content = content[:idx[0]] + repl + content[idx[1]:]
		modified = true
	}

	// 4. Onboarding/login intro mark -> 3-facet Paragrav wing emblem.
	if idx := reBrandOnb.FindStringSubmatchIndex(content); idx != nil {
		comp := submatchGroup(content, idx, 1)
		cls := submatchGroup(content, idx, 2)
		react := submatchGroup(content, idx, 3)
		repl := fmt.Sprintf(
			`var %s=({className:%s=""})=>%s.createElement("svg",{viewBox:"%s",fill:"none",xmlns:"http://www.w3.org/2000/svg",className:%s},%s.createElement("path",{d:"%s",fill:"currentColor",fillOpacity:"0.42"}),%s.createElement("path",{d:"%s",fill:"currentColor",fillOpacity:"0.46"}),%s.createElement("path",{d:"%s",fill:"currentColor",fillOpacity:"0.88"}));`,
			comp, cls, react, paragravLogoViewBox, cls,
			react, paragravLogoPath, react, paragravLogoMidBotPath, react, paragravLogoBotPath,
		)
		content = content[:idx[0]] + repl + content[idx[1]:]
		modified = true
	}

	// 5. Full-color header/navbar logo -> 3D-shaded metallic Paragrav wing emblem.
	if idx := reBrandNav.FindStringSubmatchIndex(content); idx != nil {
		comp := submatchGroup(content, idx, 1)
		cls := submatchGroup(content, idx, 2)
		idVar := submatchGroup(content, idx, 3)
		idHook := submatchGroup(content, idx, 4)
		react := submatchGroup(content, idx, 5)
		repl := fmt.Sprintf(
			`var %s=({className:%s="",style:c})=>{var %s=%s();return %s.createElement("div",{className:`+"`${c?.width||c?.height?\"\":\"w-full h-full \"}relative ${%s}`"+`,style:c},%s.createElement("svg",{width:"100%%",height:"100%%",viewBox:"%s",fill:"none",xmlns:"http://www.w3.org/2000/svg"},%s.createElement("defs",null,%s.createElement("linearGradient",{id:`+"`${%s}pg_grad_t`"+`,x1:"20%%",y1:"0%%",x2:"90%%",y2:"60%%"},%s.createElement("stop",{offset:"0%%",stopColor:"#D4D4D4"}),%s.createElement("stop",{offset:"100%%",stopColor:"#9E9E9E"})),%s.createElement("linearGradient",{id:`+"`${%s}pg_grad_m`"+`,x1:"0%%",y1:"35%%",x2:"100%%",y2:"65%%"},%s.createElement("stop",{offset:"0%%",stopColor:"#8C8C8C"}),%s.createElement("stop",{offset:"100%%",stopColor:"#646464"})),%s.createElement("linearGradient",{id:`+"`${%s}pg_grad_b`"+`,x1:"20%%",y1:"50%%",x2:"70%%",y2:"100%%"},%s.createElement("stop",{offset:"0%%",stopColor:"#4C4C4C"}),%s.createElement("stop",{offset:"100%%",stopColor:"#2B2B2B"}))),%s.createElement("path",{d:"%s",fill:`+"`url(#${%s}pg_grad_t)`"+`}),%s.createElement("path",{d:"%s",fill:`+"`url(#${%s}pg_grad_m)`"+`}),%s.createElement("path",{d:"%s",fill:`+"`url(#${%s}pg_grad_b)`"+`})))};`,
			comp, cls, idVar, idHook, react, cls, react, paragravLogoViewBox,
			react, react, idVar, react, react,
			react, idVar, react, react,
			react, idVar, react, react,
			react, paragravLogoPath, idVar,
			react, paragravLogoMidBotPath, idVar,
			react, paragravLogoBotPath, idVar,
		)
		content = content[:idx[0]] + repl + content[idx[1]:]
		modified = true
	}

	// 6. Slightly upscale prominent Paragrav UI brand mark slots (~25-35% combined
	// visual boost with the tightened viewBox) while keeping compact inline/menu
	// marks (app-logo-menu-trigger size:22, suggested-action size:16) proportionate.
	logoSizePairs := [][2]string{
		// Onboarding intro hero mark (d9a/T$a): 48px (w-12 h-12) -> 64px (w-16 h-16)
		{
			`I.createElement("div",{ref:m,className:"w-12 h-12 text-foreground"},I.createElement("div",{"data-testid":"onboarding-logo",`,
			`I.createElement("div",{ref:m,className:"w-16 h-16 text-foreground"},I.createElement("div",{"data-testid":"onboarding-logo",`,
		},
		{
			`H.createElement("div",{ref:m,className:"w-12 h-12 text-foreground"},H.createElement("div",{"data-testid":"onboarding-logo",`,
			`H.createElement("div",{ref:m,className:"w-16 h-16 text-foreground"},H.createElement("div",{"data-testid":"onboarding-logo",`,
		},
		// Mobile titlebar navbar mark (X8a/M$a): 18px -> 24px
		{
			`I.createElement(P$a,{className:"!h-[18px] !w-[18px] shrink-0 mx-2"})`,
			`I.createElement(P$a,{className:"shrink-0 mx-2",style:{width:"24px",height:"24px"}})`,
		},
		{
			`I.createElement(M$a,{className:"!h-[18px] !w-[18px] shrink-0 mx-2"})`,
			`I.createElement(M$a,{className:"shrink-0 mx-2",style:{width:"24px",height:"24px"}})`,
		},
		{
			`H.createElement(X8a,{className:"!h-[18px] !w-[18px] shrink-0 mx-2"})`,
			`H.createElement(X8a,{className:"shrink-0 mx-2",style:{width:"24px",height:"24px"}})`,
		},
		// Sidebar header logo (jz/Gz/Fz): 18px -> 20px
		{
			`"data-testid":"sidebar-header-logo"},a==="antigravity"?I.createElement(Fz,{size:18}):`,
			`"data-testid":"sidebar-header-logo"},a==="antigravity"?I.createElement(Fz,{size:20}):`,
		},
		{
			`"data-testid":"sidebar-header-logo"},a==="antigravity"?I.createElement(Gz,{size:18}):`,
			`"data-testid":"sidebar-header-logo"},a==="antigravity"?I.createElement(Gz,{size:20}):`,
		},
		{
			`"data-testid":"sidebar-header-logo"},a==="antigravity"?H.createElement(jz,{size:18}):`,
			`"data-testid":"sidebar-header-logo"},a==="antigravity"?H.createElement(jz,{size:20}):`,
		},
		// Topbar app-icon new-conversation button (jz/Gz/Fz): 24px -> 26px
		{
			`"data-testid":"app-icon-new-conversation-button",className:"shrink-0 pl-2 pr-1.5 mr-1 flex items-center text-secondary-foreground hover:text-foreground focus-visible:text-foreground transition-colors cursor-pointer"},I.createElement(Fz,{size:24})`,
			`"data-testid":"app-icon-new-conversation-button",className:"shrink-0 pl-2 pr-1.5 mr-1 flex items-center text-secondary-foreground hover:text-foreground focus-visible:text-foreground transition-colors cursor-pointer"},I.createElement(Fz,{size:26})`,
		},
		{
			`"data-testid":"app-icon-new-conversation-button",className:"shrink-0 pl-2 pr-1.5 mr-1 flex items-center text-secondary-foreground hover:text-foreground focus-visible:text-foreground transition-colors cursor-pointer"},I.createElement(Gz,{size:24})`,
			`"data-testid":"app-icon-new-conversation-button",className:"shrink-0 pl-2 pr-1.5 mr-1 flex items-center text-secondary-foreground hover:text-foreground focus-visible:text-foreground transition-colors cursor-pointer"},I.createElement(Gz,{size:26})`,
		},
		{
			`"data-testid":"app-icon-new-conversation-button",className:"shrink-0 pl-2 pr-1.5 mr-1 flex items-center text-secondary-foreground hover:text-foreground focus-visible:text-foreground transition-colors cursor-pointer"},H.createElement(jz,{size:24})`,
			`"data-testid":"app-icon-new-conversation-button",className:"shrink-0 pl-2 pr-1.5 mr-1 flex items-center text-secondary-foreground hover:text-foreground focus-visible:text-foreground transition-colors cursor-pointer"},H.createElement(jz,{size:26})`,
		},
	}
	for _, pair := range logoSizePairs {
		if strings.Contains(content, pair[0]) {
			content = strings.Replace(content, pair[0], pair[1], 1)
			modified = true
		}
	}

	if modified && !strings.Contains(content, "__agParagravBrandPatch") {
		content = "/*__agParagravBrandPatch*/" + content
	}
	if modified {
		fmt.Println("[web-patch] Successfully applied Paragrav UI branding pass (__agParagravBrandPatch)")
	}
	return content, modified
}

// PatchDisableOpenInNewTab removes the "Open in New Tab" feature (conversation context
// menu item, windowNavigationFeature supportsNewBrowserTab flag, Shortcuts entry, and
// media context menu Open in New Tab item) that does not apply in the single-WebView
// Android app shell.
func PatchDisableOpenInNewTab(content string) (string, bool) {
	if strings.Contains(content, "__agDisableOpenInNewTabPatch") {
		fmt.Println("[web-patch] Disable Open in New Tab patch already present in main.js")
		return content, false
	}

	modified := false
	pairs := [][2]string{
		{
			`{runtimeGating:{host:[ej.Web]},feature:{supportsNewBrowserTab:!0,usesBrowserPopups:!0}}`,
			`{runtimeGating:{host:[ej.Web]},feature:{/*__agDisableOpenInNewTabPatch*/supportsNewBrowserTab:!1,usesBrowserPopups:!0}}`,
		},
	}
	for _, pair := range pairs {
		if strings.Contains(content, pair[0]) {
			content = strings.Replace(content, pair[0], pair[1], 1)
			modified = true
		}
	}
	if idx := reDisableTabMenu.FindStringSubmatchIndex(content); idx != nil {
		v := submatchGroup(content, idx, 1)
		content = content[:idx[0]] + v + "=void 0;" + content[idx[1]:]
		modified = true
	}
	if loc := reDisableTabShortcut.FindStringIndex(content); loc != nil {
		sub := reDisableTabShortcut.ReplaceAllString(content[loc[0]:loc[1]], `var ${1}=[]`)
		content = content[:loc[0]] + sub + content[loc[1]:]
		modified = true
	}
	if idx := reDisableTabMedia.FindStringSubmatchIndex(content); idx != nil {
		h := submatchGroup(content, idx, 1)
		p := submatchGroup(content, idx, 2)
		content = content[:idx[0]] + fmt.Sprintf(`%s=%s.runtimeEnvironment?.host;var %s=!1,`, h, h, p) + content[idx[1]:]
		modified = true
	}

	if modified {
		fmt.Println("[web-patch] Successfully disabled Open in New Tab (__agDisableOpenInNewTabPatch)")
	} else {
		fmt.Fprintln(os.Stderr, "[web-patch] WARNING: Open in New Tab patterns did not match in main.js")
	}
	return content, modified
}

func detectSettingsSectionComp(content string) string {
	matches := reEmbedSectionComp.FindAllStringSubmatch(content, -1)
	if len(matches) != 1 {
		return ""
	}
	return matches[0][1]
}

// PatchEmbeddedSettingsScreens promotes Account (under Preferences), Catalogue (under Agent)
// and Remote (under System) into native Settings screens rendered inline via the detected
// Settings section wrapper (e.g. NW/OW/Q1) inside settings-main-scroller and mobile Settings
// drill-down (Dzd), instead of opening modals.
// The Marketplace/Plugins Catalogue card keeps its modal behavior.
func PatchEmbeddedSettingsScreens(content string) (string, bool) {
	if strings.Contains(content, "__agEmbeddedSettingsScreensPatch") {
		fmt.Println("[web-patch] Embedded Settings screens patch already present in main.js")
		return content, false
	}

	modified := false
	pairs := [][2]string{
		{
			`{screen:"General",section:"preferences"},{screen:"Appearance",section:"preferences"}`,
			`{screen:"General",section:"preferences"},{screen:"Engine",section:"preferences"},{screen:"Appearance",section:"preferences"}`,
		},
		{
			"{screen:\"Customizations\",section:\"agent\"},\n{screen:\"Environments\",section:\"system\"},{screen:\"Devices\",section:\"system\"},{screen:\"Credentials\",section:\"system\"}",
			"{screen:\"Customizations\",section:\"agent\"},{screen:\"Catalogue\",section:\"agent\"},\n{screen:\"Environments\",section:\"system\"},{screen:\"Devices\",section:\"system\"},{screen:\"Credentials\",section:\"system\"},{screen:\"Remote\",section:\"system\"}",
		},
		{
			"{screen:\"Customizations\",section:\"agent\"},{screen:\"Environments\",\nsection:\"system\"},{screen:\"Credentials\",section:\"system\"}",
			"{screen:\"Customizations\",section:\"agent\"},{screen:\"Catalogue\",section:\"agent\"},{screen:\"Environments\",\nsection:\"system\"},{screen:\"Credentials\",section:\"system\"},{screen:\"Remote\",section:\"system\"}",
		},
		{
			`case "Customizations":return"extension";case "Environments":case "Credentials":return"terminal";`,
			`case "Account":return"person";case "Engine":return"deployed_code";case "Customizations":return"extension";case "Catalogue":return"apps";case "Environments":case "Credentials":return"terminal";case "Remote":return"computer";`,
		},
		{
			`Voice:["speech","audio"]};function K0c(a){`,
			`Voice:["speech","audio"],Engine:["engine","opencode","antigravity","runtime","switch","binary"],Catalogue:["catalogue","plugins","skills","mcp","extensions"],Remote:["remote","desktop","qr","pair","workspace","byok"]};function K0c(a){`,
		},
		{
			`Voice:["speech","audio"]};function eBd(a){`,
			`Voice:["speech","audio"],Engine:["engine","opencode","antigravity","runtime","switch","binary"],Catalogue:["catalogue","plugins","skills","mcp","extensions"],Remote:["remote","desktop","qr","pair","workspace","byok"]};function eBd(a){`,
		},
		{
			`case "Provide Feedback":return I.createElement(PNc,null);default:return null}}`,
			`case "Provide Feedback":return I.createElement(PNc,null);case "ManageAccount":return I.createElement(_AgAccountSettingsScreen,{isActive:b});case "Engine":return I.createElement(_AgEngineSettingsScreen,{isActive:b});case "Catalogue":return I.createElement(_AgCatalogueSettingsScreen,{isActive:b});case "Remote":return I.createElement(_AgRemoteSettingsScreen,{isActive:b});default:return null}}` +
				`/*__agEmbeddedSettingsScreensPatch*/` +
				`function _AgAccountSettingsScreen({isActive:a=!0}){var r=(0,I.useRef)(null);(0,I.useEffect)(()=>{if(!a||!r.current)return;var m=window.__agGoogleAccounts;if(m&&typeof m.mountEmbedded==="function"){return m.mountEmbedded(r.current)}},[a]);return I.createElement(OW,{title:"Account",description:"Manage your plan, credentials, and account connections."},I.createElement("div",{ref:r,"data-testid":"settings-account-screen",className:"w-full min-w-0"}))}` +
				`function _AgEngineSettingsScreen({isActive:a=!0}){var r=(0,I.useRef)(null);(0,I.useEffect)(()=>{if(!a||!r.current)return;var m=window.__agEngineSwitcher;if(m&&typeof m.mountEmbedded==="function"){return m.mountEmbedded(r.current)}},[a]);return I.createElement(OW,{title:"Engine",description:"Switch between Antigravity and OpenCode, manage binaries, and sync BYOK / Local AI."},I.createElement("div",{ref:r,"data-testid":"settings-engine-screen",className:"w-full min-w-0"}))}` +
				`function _AgCatalogueSettingsScreen({isActive:a=!0}){var r=(0,I.useRef)(null);(0,I.useEffect)(()=>{if(!a||!r.current)return;var c=window.__agCatalogue;if(c&&typeof c.mountEmbedded==="function"){var t=window.__agPendingCatalogueTab||"plugins";window.__agPendingCatalogueTab="";return c.mountEmbedded(r.current,{initialTab:t})}},[a]);return I.createElement(OW,{title:"Catalogue",description:"Install community plugins, agent skills, and MCP servers directly into ~/.gemini/config"},I.createElement("div",{ref:r,"data-testid":"settings-catalogue-screen",className:"w-full min-w-0"}))}` +
				`function _AgRemoteSettingsScreen({isActive:a=!0}){var r=(0,I.useRef)(null);(0,I.useEffect)(()=>{if(!a||!r.current)return;var m=window.__agRemoteDesktop;if(m&&typeof m.mountEmbedded==="function"){var o=window.__agPendingRemoteOpts||{};window.__agPendingRemoteOpts=null;return m.mountEmbedded(r.current,o)}},[a]);return I.createElement(OW,{title:"Remote",description:"Switch between Android and Desktop workspaces or pair a Desktop PC."},I.createElement("div",{ref:r,"data-testid":"settings-remote-screen",className:"w-full min-w-0"}))}`,
		},
		{
			`case "Provide Feedback":return H.createElement(Ktd,null);default:return null}}`,
			`case "Provide Feedback":return H.createElement(Ktd,null);case "ManageAccount":return H.createElement(_AgAccountSettingsScreen,{isActive:b});case "Engine":return H.createElement(_AgEngineSettingsScreen,{isActive:b});case "Catalogue":return H.createElement(_AgCatalogueSettingsScreen,{isActive:b});case "Remote":return H.createElement(_AgRemoteSettingsScreen,{isActive:b});default:return null}}` +
				`/*__agEmbeddedSettingsScreensPatch*/` +
				`function _AgAccountSettingsScreen({isActive:a=!0}){var r=(0,H.useRef)(null);(0,H.useEffect)(()=>{if(!a||!r.current)return;var m=window.__agGoogleAccounts;if(m&&typeof m.mountEmbedded==="function"){return m.mountEmbedded(r.current)}},[a]);return H.createElement(Q1,{title:"Account",description:"Manage your plan, credentials, and account connections."},H.createElement("div",{ref:r,"data-testid":"settings-account-screen",className:"w-full min-w-0"}))}` +
				`function _AgEngineSettingsScreen({isActive:a=!0}){var r=(0,H.useRef)(null);(0,H.useEffect)(()=>{if(!a||!r.current)return;var m=window.__agEngineSwitcher;if(m&&typeof m.mountEmbedded==="function"){return m.mountEmbedded(r.current)}},[a]);return H.createElement(Q1,{title:"Engine",description:"Switch between Antigravity and OpenCode, manage binaries, and sync BYOK / Local AI."},H.createElement("div",{ref:r,"data-testid":"settings-engine-screen",className:"w-full min-w-0"}))}` +
				`function _AgCatalogueSettingsScreen({isActive:a=!0}){var r=(0,H.useRef)(null);(0,H.useEffect)(()=>{if(!a||!r.current)return;var c=window.__agCatalogue;if(c&&typeof c.mountEmbedded==="function"){var t=window.__agPendingCatalogueTab||"plugins";window.__agPendingCatalogueTab="";return c.mountEmbedded(r.current,{initialTab:t})}},[a]);return H.createElement(Q1,{title:"Catalogue",description:"Install community plugins, agent skills, and MCP servers directly into ~/.gemini/config"},H.createElement("div",{ref:r,"data-testid":"settings-catalogue-screen",className:"w-full min-w-0"}))}` +
				`function _AgRemoteSettingsScreen({isActive:a=!0}){var r=(0,H.useRef)(null);(0,H.useEffect)(()=>{if(!a||!r.current)return;var m=window.__agRemoteDesktop;if(m&&typeof m.mountEmbedded==="function"){var o=window.__agPendingRemoteOpts||{};window.__agPendingRemoteOpts=null;return m.mountEmbedded(r.current,o)}},[a]);return H.createElement(Q1,{title:"Remote",description:"Switch between Android and Desktop workspaces or pair a Desktop PC."},H.createElement("div",{ref:r,"data-testid":"settings-remote-screen",className:"w-full min-w-0"}))}`,
		},
		{
			`B=chrome.i18n.getMessage("3979450167371298764"),D=chrome.i18n.getMessage("8261739626463406868"),E=A?y?.slice(10):void 0,`,
			`B=chrome.i18n.getMessage("3979450167371298764"),D=chrome.i18n.getMessage("8261739626463406868");(0,I.useEffect)(()=>{var _fn=(_scr,_opts)=>{if(_scr==="Catalogue"&&_opts&&_opts.tab){window.__agPendingCatalogueTab=String(_opts.tab);if(window.__agCatalogue&&typeof window.__agCatalogue.setEmbeddedTab==="function")window.__agCatalogue.setEmbeddedTab(String(_opts.tab))}if(_scr==="Remote"&&_opts)window.__agPendingRemoteOpts=_opts;C(_scr);r.replace([_scr]);return!0};window.__agSettingsNavigateScreen=_fn;return()=>{if(window.__agSettingsNavigateScreen===_fn)delete window.__agSettingsNavigateScreen}},[C,r.replace]);var E=A?y?.slice(10):void 0,`,
		},
		{
			`B=chrome.i18n.getMessage("3979450167371298764"),D=chrome.i18n.getMessage("8261739626463406868"),`,
			`B=chrome.i18n.getMessage("3979450167371298764"),D=chrome.i18n.getMessage("8261739626463406868");(0,I.useEffect)(()=>{var _fn=(_scr,_opts)=>{if(_scr==="Catalogue"&&_opts&&_opts.tab){window.__agPendingCatalogueTab=String(_opts.tab);if(window.__agCatalogue&&typeof window.__agCatalogue.setEmbeddedTab==="function")window.__agCatalogue.setEmbeddedTab(String(_opts.tab))}if(_scr==="Remote"&&_opts)window.__agPendingRemoteOpts=_opts;C(_scr);r.replace([_scr]);return!0};window.__agSettingsNavigateScreen=_fn;return()=>{if(window.__agSettingsNavigateScreen===_fn)delete window.__agSettingsNavigateScreen}},[C,r.replace]);var `,
		},
		{
			`z=chrome.i18n.getMessage("3979450167371298764"),B=chrome.i18n.getMessage("8261739626463406868");return H.createElement("div",{ref:q.setHost,`,
			`z=chrome.i18n.getMessage("3979450167371298764"),B=chrome.i18n.getMessage("8261739626463406868");(0,H.useEffect)(()=>{var _fn=(_scr,_opts)=>{if(_scr==="Catalogue"&&_opts&&_opts.tab){window.__agPendingCatalogueTab=String(_opts.tab);if(window.__agCatalogue&&typeof window.__agCatalogue.setEmbeddedTab==="function")window.__agCatalogue.setEmbeddedTab(String(_opts.tab))}if(_scr==="Remote"&&_opts)window.__agPendingRemoteOpts=_opts;A(_scr);q.replace([_scr]);return!0};window.__agSettingsNavigateScreen=_fn;return()=>{if(window.__agSettingsNavigateScreen===_fn)delete window.__agSettingsNavigateScreen}},[A,q.replace]);return H.createElement("div",{ref:q.setHost,`,
		},
		{
			`function q1c({isOpen:a=!0,suppressInitialAnnouncement:b=!1}={}){var {redirectScreen:c}=sW(),`,
			`function q1c({isOpen:a=!0,suppressInitialAnnouncement:b=!1}={}){var {redirectScreen:c,navigateToScreen:_agNavScreen}=sW(),`,
		},
		{
			`function o1c({isOpen:a=!0,suppressInitialAnnouncement:b=!1}={}){var {redirectScreen:c}=tW(),`,
			`function o1c({isOpen:a=!0,suppressInitialAnnouncement:b=!1}={}){var {redirectScreen:c,navigateToScreen:_agNavScreen}=tW(),`,
		},
		{
			`function ABd({isOpen:a=!0}={}){var {redirectScreen:b}=A1(),c=Fl(XD),`,
			`function ABd({isOpen:a=!0}={}){var {redirectScreen:b,navigateToScreen:_agNavScreen}=A1(),c=Fl(XD),`,
		},
		{
			`(0,I.useEffect)(()=>{S&&R.fireEvent("settings_page_viewed",{extra:{screen:H}})},[R,S,H]);C=CM();`,
			`(0,I.useEffect)(()=>{S&&R.fireEvent("settings_page_viewed",{extra:{screen:H}})},[R,S,H]);var _agIsMob=CM();(0,I.useEffect)(()=>{if(_agIsMob)return;var _fn=(_scr,_opts)=>{if(_scr==="Catalogue"&&_opts&&_opts.tab){window.__agPendingCatalogueTab=String(_opts.tab);if(window.__agCatalogue&&typeof window.__agCatalogue.setEmbeddedTab==="function")window.__agCatalogue.setEmbeddedTab(String(_opts.tab))}if(_scr==="Remote"&&_opts)window.__agPendingRemoteOpts=_opts;_agNavScreen(_scr);return!0};window.__agSettingsNavigateScreen=_fn;return()=>{if(window.__agSettingsNavigateScreen===_fn)delete window.__agSettingsNavigateScreen}},[_agIsMob,_agNavScreen]);C=_agIsMob;`,
		},
		{
			`(0,I.useEffect)(()=>{S&&R.fireEvent("settings_page_viewed",{extra:{screen:H}})},[R,S,H]);C=DM();`,
			`(0,I.useEffect)(()=>{S&&R.fireEvent("settings_page_viewed",{extra:{screen:H}})},[R,S,H]);var _agIsMob=DM();(0,I.useEffect)(()=>{if(_agIsMob)return;var _fn=(_scr,_opts)=>{if(_scr==="Catalogue"&&_opts&&_opts.tab){window.__agPendingCatalogueTab=String(_opts.tab);if(window.__agCatalogue&&typeof window.__agCatalogue.setEmbeddedTab==="function")window.__agCatalogue.setEmbeddedTab(String(_opts.tab))}if(_scr==="Remote"&&_opts)window.__agPendingRemoteOpts=_opts;_agNavScreen(_scr);return!0};window.__agSettingsNavigateScreen=_fn;return()=>{if(window.__agSettingsNavigateScreen===_fn)delete window.__agSettingsNavigateScreen}},[_agIsMob,_agNavScreen]);C=_agIsMob;`,
		},
		{
			`var G=yC();(0,H.useEffect)(()=>{G.fireEvent("settings_page_viewed",{extra:{screen:A}})},[G,A]);return VL()?`,
			`var G=yC();(0,H.useEffect)(()=>{G.fireEvent("settings_page_viewed",{extra:{screen:A}})},[G,A]);var _agIsMob=VL();(0,H.useEffect)(()=>{if(_agIsMob)return;var _fn=(_scr,_opts)=>{if(_scr==="Catalogue"&&_opts&&_opts.tab){window.__agPendingCatalogueTab=String(_opts.tab);if(window.__agCatalogue&&typeof window.__agCatalogue.setEmbeddedTab==="function")window.__agCatalogue.setEmbeddedTab(String(_opts.tab))}if(_scr==="Remote"&&_opts)window.__agPendingRemoteOpts=_opts;_agNavScreen(_scr);return!0};window.__agSettingsNavigateScreen=_fn;return()=>{if(window.__agSettingsNavigateScreen===_fn)delete window.__agSettingsNavigateScreen}},[_agIsMob,_agNavScreen]);return _agIsMob?`,
		},
		{
			`d==="Running"&&I.createElement(WRc,null),p&&H==="Credentials"&&I.createElement(bNc,null)),I.createElement(o1c,{shownScreen:H,screenStatus:n,isOpen:a}),`,
			`d==="Running"&&I.createElement(WRc,null),p&&H==="Credentials"&&I.createElement(bNc,null),d==="ManageAccount"&&I.createElement(_AgAccountSettingsScreen,{isActive:a&&d==="ManageAccount"}),d==="Engine"&&I.createElement(_AgEngineSettingsScreen,{isActive:a&&d==="Engine"}),d==="Catalogue"&&I.createElement(_AgCatalogueSettingsScreen,{isActive:a&&d==="Catalogue"}),d==="Remote"&&I.createElement(_AgRemoteSettingsScreen,{isActive:a&&d==="Remote"})),I.createElement(o1c,{shownScreen:H,screenStatus:n,isOpen:a}),`,
		},
		{
			`d==="Running"&&I.createElement(URc,null),p&&H==="Credentials"&&I.createElement($Mc,null)),I.createElement(m1c,{shownScreen:H,screenStatus:n,isOpen:a}),`,
			`d==="Running"&&I.createElement(URc,null),p&&H==="Credentials"&&I.createElement($Mc,null),d==="ManageAccount"&&I.createElement(_AgAccountSettingsScreen,{isActive:a&&d==="ManageAccount"}),d==="Engine"&&I.createElement(_AgEngineSettingsScreen,{isActive:a&&d==="Engine"}),d==="Catalogue"&&I.createElement(_AgCatalogueSettingsScreen,{isActive:a&&d==="Catalogue"}),d==="Remote"&&I.createElement(_AgRemoteSettingsScreen,{isActive:a&&d==="Remote"})),I.createElement(m1c,{shownScreen:H,screenStatus:n,isOpen:a}),`,
		},
		{
			`c==="Running"&&H.createElement(txd,null),n&&A==="Credentials"&&H.createElement(Wsd,null)),H.createElement(zBd,{shownScreen:A,screenStatus:m,isOpen:a}))`,
			`c==="Running"&&H.createElement(txd,null),n&&A==="Credentials"&&H.createElement(Wsd,null),c==="ManageAccount"&&H.createElement(_AgAccountSettingsScreen,{isActive:a&&c==="ManageAccount"}),c==="Engine"&&H.createElement(_AgEngineSettingsScreen,{isActive:a&&c==="Engine"}),c==="Catalogue"&&H.createElement(_AgCatalogueSettingsScreen,{isActive:a&&c==="Catalogue"}),c==="Remote"&&H.createElement(_AgRemoteSettingsScreen,{isActive:a&&c==="Remote"})),H.createElement(zBd,{shownScreen:A,screenStatus:m,isOpen:a}))`,
		},
	}

	for _, pair := range pairs {
		if strings.Contains(content, pair[0]) {
			content = strings.Replace(content, pair[0], pair[1], 1)
			modified = true
		}
	}

	// Structural regex fallbacks for future Antigravity versions (only run when literal didn't match)
	if !strings.Contains(content, `{screen:"Catalogue",section:"agent"}`) {
		if loc := reEmbedRegistry.FindStringIndex(content); loc != nil {
			sub := reEmbedRegistry.ReplaceAllString(content[loc[0]:loc[1]], `${1}{screen:"Catalogue",section:"agent"},${2}${3},{screen:"Remote",section:"system"}`)
			content = content[:loc[0]] + sub + content[loc[1]:]
			modified = true
		}
	}
	if !strings.Contains(content, `Catalogue:["catalogue","plugins","skills","mcp","extensions"]`) {
		if loc := reEmbedKeywords.FindStringIndex(content); loc != nil {
			sub := reEmbedKeywords.ReplaceAllString(content[loc[0]:loc[1]], `${1},Engine:["engine","opencode","antigravity","runtime","switch","binary"],Catalogue:["catalogue","plugins","skills","mcp","extensions"],Remote:["remote","desktop","qr","pair","workspace","byok"]${2}`)
			content = content[:loc[0]] + sub + content[loc[1]:]
			modified = true
		}
	}
	if !strings.Contains(content, `__agEmbeddedSettingsScreensPatch`) {
		if idx := reEmbedSwitch.FindStringSubmatchIndex(content); idx != nil {
			rLib := submatchGroup(content, idx, 2)
			secComp := detectSettingsSectionComp(content)
			if secComp == "" {
				fmt.Fprintln(os.Stderr, "[web-patch] WARNING: could not uniquely detect Settings section wrapper component in main.js")
			} else {
				repl := submatchGroup(content, idx, 1) +
					fmt.Sprintf(`case "ManageAccount":return %s.createElement(_AgAccountSettingsScreen,{isActive:b});case "Engine":return %s.createElement(_AgEngineSettingsScreen,{isActive:b});case "Catalogue":return %s.createElement(_AgCatalogueSettingsScreen,{isActive:b});case "Remote":return %s.createElement(_AgRemoteSettingsScreen,{isActive:b});`, rLib, rLib, rLib, rLib) +
					submatchGroup(content, idx, 3) +
					`/*__agEmbeddedSettingsScreensPatch*/` +
					fmt.Sprintf(`function _AgAccountSettingsScreen({isActive:a=!0}){var r=(0,%s.useRef)(null);(0,%s.useEffect)(()=>{if(!a||!r.current)return;var m=window.__agGoogleAccounts;if(m&&typeof m.mountEmbedded==="function"){return m.mountEmbedded(r.current)}},[a]);return %s.createElement(%s,{title:"Account",description:"Manage your plan, credentials, and account connections."},%s.createElement("div",{ref:r,"data-testid":"settings-account-screen",className:"w-full min-w-0"}))}`, rLib, rLib, rLib, secComp, rLib) +
					fmt.Sprintf(`function _AgEngineSettingsScreen({isActive:a=!0}){var r=(0,%s.useRef)(null);(0,%s.useEffect)(()=>{if(!a||!r.current)return;var m=window.__agEngineSwitcher;if(m&&typeof m.mountEmbedded==="function"){return m.mountEmbedded(r.current)}},[a]);return %s.createElement(%s,{title:"Engine",description:"Switch between Antigravity and OpenCode, manage binaries, and sync BYOK / Local AI."},%s.createElement("div",{ref:r,"data-testid":"settings-engine-screen",className:"w-full min-w-0"}))}`, rLib, rLib, rLib, secComp, rLib) +
					fmt.Sprintf(`function _AgCatalogueSettingsScreen({isActive:a=!0}){var r=(0,%s.useRef)(null);(0,%s.useEffect)(()=>{if(!a||!r.current)return;var c=window.__agCatalogue;if(c&&typeof c.mountEmbedded==="function"){var t=window.__agPendingCatalogueTab||"plugins";window.__agPendingCatalogueTab="";return c.mountEmbedded(r.current,{initialTab:t})}},[a]);return %s.createElement(%s,{title:"Catalogue",description:"Install community plugins, agent skills, and MCP servers directly into ~/.gemini/config"},%s.createElement("div",{ref:r,"data-testid":"settings-catalogue-screen",className:"w-full min-w-0"}))}`, rLib, rLib, rLib, secComp, rLib) +
					fmt.Sprintf(`function _AgRemoteSettingsScreen({isActive:a=!0}){var r=(0,%s.useRef)(null);(0,%s.useEffect)(()=>{if(!a||!r.current)return;var m=window.__agRemoteDesktop;if(m&&typeof m.mountEmbedded==="function"){var o=window.__agPendingRemoteOpts||{};window.__agPendingRemoteOpts=null;return m.mountEmbedded(r.current,o)}},[a]);return %s.createElement(%s,{title:"Remote",description:"Switch between Android and Desktop workspaces or pair a Desktop PC."},%s.createElement("div",{ref:r,"data-testid":"settings-remote-screen",className:"w-full min-w-0"}))}`, rLib, rLib, rLib, secComp, rLib)
				content = content[:idx[0]] + repl + content[idx[1]:]
				modified = true
			}
		}
	}
	if !strings.Contains(content, `navigateToScreen:_agNavScreen`) {
		if idx := reEmbedDesktop1.FindStringSubmatchIndex(content); idx != nil {
			red := submatchGroup(content, idx, 2)
			hook := submatchGroup(content, idx, 3)
			repl := strings.Replace(submatchGroup(content, idx, 1), fmt.Sprintf(`{redirectScreen:%s}=%s()`, red, hook), fmt.Sprintf(`{redirectScreen:%s,navigateToScreen:_agNavScreen}=%s()`, red, hook), 1)
			content = content[:idx[0]] + repl + content[idx[1]:]
			modified = true
		}
	}
	if !strings.Contains(content, `var _agIsMob=`) {
		if idx := reEmbedDesktop2.FindStringSubmatchIndex(content); idx != nil {
			rLib := submatchGroup(content, idx, 2)
			mobFn := submatchGroup(content, idx, 5)
			tail := submatchGroup(content, idx, 4)
			newTail := strings.Replace(tail, mobFn+"()", "_agIsMob", 1)
			repl := submatchGroup(content, idx, 1) +
				fmt.Sprintf(`var _agIsMob=%s();(0,%s.useEffect)(()=>{if(_agIsMob)return;var _fn=(_scr,_opts)=>{if(_scr==="Catalogue"&&_opts&&_opts.tab){window.__agPendingCatalogueTab=String(_opts.tab);if(window.__agCatalogue&&typeof window.__agCatalogue.setEmbeddedTab==="function")window.__agCatalogue.setEmbeddedTab(String(_opts.tab))}if(_scr==="Remote"&&_opts)window.__agPendingRemoteOpts=_opts;_agNavScreen(_scr);return!0};window.__agSettingsNavigateScreen=_fn;return()=>{if(window.__agSettingsNavigateScreen===_fn)delete window.__agSettingsNavigateScreen}},[_agIsMob,_agNavScreen]);`, mobFn, rLib) +
				newTail
			content = content[:idx[0]] + repl + content[idx[1]:]
			modified = true
		}
	}
	if !strings.Contains(content, `==="Catalogue"&&`) {
		if idx := reEmbedDeskRend.FindStringSubmatchIndex(content); idx != nil {
			stVar := submatchGroup(content, idx, 2)
			rLib := submatchGroup(content, idx, 3)
			repl := submatchGroup(content, idx, 1) +
				fmt.Sprintf(`,%s==="ManageAccount"&&%s.createElement(_AgAccountSettingsScreen,{isActive:a&&%s==="ManageAccount"}),%s==="Engine"&&%s.createElement(_AgEngineSettingsScreen,{isActive:a&&%s==="Engine"}),%s==="Catalogue"&&%s.createElement(_AgCatalogueSettingsScreen,{isActive:a&&%s==="Catalogue"}),%s==="Remote"&&%s.createElement(_AgRemoteSettingsScreen,{isActive:a&&%s==="Remote"})`, stVar, rLib, stVar, stVar, rLib, stVar, stVar, rLib, stVar, stVar, rLib, stVar) +
				submatchGroup(content, idx, 5)
			content = content[:idx[0]] + repl + content[idx[1]:]
			modified = true
		}
	}

	if modified {
		fmt.Println("[web-patch] Successfully embedded Engine, Catalogue & Remote Settings screens (__agEmbeddedSettingsScreensPatch)")
	} else {
		fmt.Fprintln(os.Stderr, "[web-patch] WARNING: Embedded Settings screen patterns did not match in main.js")
	}
	return content, modified
}

// VerifyPatchedContent executes all post-patch assertions and regression guards
// (exact 1:1 parity with web/patch_main.py verify_patched_content), returning
// the list of failed check names (empty slice means every check passed).
func VerifyPatchedContent(content string) []string {
	mpsAnchor, _ := mobileProjectSettingsSwitchAnchor(content)
	secComp := detectSettingsSectionComp(content)
	checks := []struct {
		name string
		ok   bool
	}{
		// Appearance
		{"appearance:desktop_mode", strings.Contains(content, "Desktop Mode") && strings.Contains(content, "ag_desktop_mode")},
		{"appearance:desktop_mode_token", strings.Contains(content, "window.Android.setDesktopMode(window.__AG_NATIVE_BRIDGE_TOKEN__||'',v)")},
		{"appearance:no_legacy_ai_models", !strings.Contains(content, "AI Models & API Keys")},
		{"appearance:no_legacy_catalogue", !strings.Contains(content, "Skills & Plugins Catalogue")},
		// Voice input
		{"voice_input:exp_flags", strings.Contains(content, `==="enable-audio-transcription"||`) && strings.Contains(content, "this.experimentEnabledProviders.set(")},
		{"voice_input:has_microphone", strings.Contains(content, "window.__agVoiceBridge?.hasMicrophone?.()")},
		{"voice_input:rpc_bridge", strings.Contains(content, "window.__agVoiceBridge.streamAudioTranscription(")},
		{"voice_input:native_mic_bypass", strings.Contains(content, "window.__agVoiceBridge?.shouldUseNativeMic?.()")},
		// Onboarding layout & mobile non-sandboxed terminal defaults
		{"onboarding:card_1", strings.Contains(content, `className:"relative border border-border bg-card rounded-2xl shadow-sm !bg-card/90 w-full max-w-[440px] box-border max-h-[440px] overflow-y-auto [scrollbar-gutter:stable_both-edges] p-6 flex flex-col items-center gap-4 mb-4"`)},
		{"onboarding:card_1_stretch", strings.Contains(content, `className:"relative border border-border bg-card rounded-2xl shadow-sm !bg-card/90 w-full max-w-[440px] box-border max-h-[440px] overflow-y-auto [scrollbar-gutter:stable_both-edges] p-6 flex flex-col items-stretch gap-4 mb-4"`)},
		{"onboarding:no_fixed_480px_cards", !strings.Contains(content, "w-[480px] max-w-full")},
		{"onboarding:card_2", strings.Contains(content, `className:"w-full max-w-[440px] box-border min-h-0 max-h-full flex flex-col overflow-hidden p-6"`)},
		{"onboarding:card_3", strings.Contains(content, `className:"w-full max-w-[440px] box-border p-6"`)},
		{"onboarding:no_enableTerminalSandbox_true", !strings.Contains(content, "enableTerminalSandbox:!0") && !strings.Contains(content, "ENABLE_TERMINAL_SANDBOX]:!0")},
		{"onboarding:no_sandboxMode_true", !strings.Contains(content, "sandboxMode:!0")},
		{"onboarding:enableTerminalSandbox_false", reVerifyTermSandboxFalse.MatchString(content)},
		{"onboarding:default_sandboxMode_false", reVerifyDefaultSandboxFalse.MatchString(content)},
		// MCP & Plugins fallback
		{"mcp_plugins_fallback", strings.Contains(content, "__agMcpPluginsFallback")},
		// Voice mode AudioWorklet & mic fallback
		{"voice_mode_worklet", strings.Contains(content, "__agVoiceMicWorkletPatch")},
		{"voice_mode_worklet:gum_fallback", strings.Contains(content, "window.Android?.cancelVoiceRecognition?.")},
		// Remote projects startup
		{"remote_startup:ui_flag", strings.Contains(content, "__agRemoteStartupPatch")},
		{"remote_startup:all_flags", strings.Contains(content, `for(var _f of["enable-audio-transcription","enable-remote-ai","enable-github-decorator","enable-voice-relay","enable-i18n"])`)},
		{"remote_startup:mendel_retry", strings.Contains(content, "__agMendelRetried")},
		{"remote_startup:cloud_stream_poll", strings.Contains(content, "listProjects({backend:2},{signal:")},
		{"remote_startup:gh_repo_retry", strings.Contains(content, "}).catch(()=>\n{t.current=!1;") || strings.Contains(content, "}).catch(()=>{t.current=!1;")},
		// Agent state stream resync & older-messages resume resilience
		{"agent_stream_resync", strings.Contains(content, "__agStreamResyncPatch") && strings.Contains(content, "(_isLoc()?12E4:2E4)")},
		{"agent_stream_resync:page_update_resilience", strings.Contains(content, "__agPageUpdateResiliencePatch") && strings.Contains(content, "_agCtl:_ctl")},
		{"older_messages_resume", strings.Contains(content, "__agOlderMessagesResumePatch") && strings.Contains(content, `document.visibilityState==="hidden"?void 0:{phase:"error"}`)},
		// Composer '+' button IME conflict fix
		{"composer_plus:marker", strings.Contains(content, "__agComposerPlusPatch")},
		{
			"composer_plus:button_type",
			strings.Contains(content, `type:"button","aria-label":"Add context"`) ||
				strings.Contains(content, `"type":"button","aria-label":"Add context"`) ||
				(strings.Contains(content, `type:"button","aria-label":`) && strings.Contains(content, `"chat-composer-attach"`)),
		},
		// Default project directory
		{"default_project_dir:open", strings.Contains(content, "__agDefaultProjectDirPatch")},
		{"default_project_dir:picker_guard", strings.Contains(content, "var _agInit=")},
		// Mobile Project Settings
		{"mobile_project_settings:tec", strings.Contains(content, "__agMobileProjectSettingsPatch")},
		{"mobile_project_settings:switch", mpsAnchor != -1},
		{"mobile_project_settings:switch_single", strings.Count(content, MobileProjectSettingsCases) == 1},
		{"mobile_project_settings:xec", strings.Contains(content, "_agPid=")},
		{"mobile_project_settings:hide_projs_hook", regexp.MustCompile(`var _agHideProjs=!![A-Za-z0-9_$]+\(\)\.get\("settings"\)\?\.hideProjects;`).MatchString(content)},
		// Remote avatar spacer & Remote Control boot/hydration guard
		{"remote_avatar_spacer", strings.Contains(content, "__agRemoteAvatarSpacerPatch")},
		{"remote_control_boot:onboarding_disabled", strings.Contains(content, "__agRemoteControlBootPatch") && strings.Contains(content, `/*__agRemoteControlBootPatch*/onboarding:{feature:{enabled:!1,screens:[]}},machineSwitcher:`)},
		{"remote_control_boot:xef_empty_snapshot_init", strings.Contains(content, `(b||!this.initialized)&&(this.rootProvider.setState(d),this.initialized=!0,`)},
		{"remote_control_boot:xef_error_init", strings.Contains(content, `onError:_agErr=>{if(!this.initialized&&(Xj()||_agErr?.code===12||_agErr?.code===5)){this.initialized=!0;`)},
		// Google accounts quota hooks
		{"google_accounts_hooks", strings.Contains(content, "__agGoogleAccountsPatch")},
		{"google_accounts_hooks:quota_fetcher", strings.Contains(content, "window.__agGoogleAccounts?.setQuotaFetcher?.")},
		{"google_accounts_hooks:quota_summary", strings.Contains(content, "window.__agGoogleAccounts?.onQuotaSummary?.")},
		{"google_accounts_hooks:user_status_refresh", strings.Contains(content, "window.__agUserStatusRefresh=")},
		{"google_accounts_hooks:force_refresh", strings.Contains(content, "forceRefresh:!0")},
		// Desktop portrait UX (all 9 v2.42.0 sub-patches)
		{"desktop_portrait:sb", strings.Contains(content, "__agDesktopPortraitPatch")},
		{"desktop_portrait:aux", strings.Contains(content, `{runtimeGating:{host:[ej.Web.Desktop]},feature:{/*__agPortraitAuxPanePatch*/location:"responsive",closeSidePanelPopoverOnNavigation:!0}}`)},
		{"desktop_portrait:touch", strings.Contains(content, `{runtimeGating:{host:[ej.Web.Desktop]},feature:{enabled:typeof window!=="undefined"&&(!!window.Android||navigator.maxTouchPoints>0)}}`)},
		{"desktop_portrait:modal_fullscreen", regexp.MustCompile(`_agNarrow=[^,]+,[A-Za-z0-9_$]+=[A-Za-z0-9_$]+\.get\("settingsNavigation"\)\?\.modalFullScreen===\s*!0\|\|_agNarrow,`).MatchString(content)},
		{"desktop_portrait:hM", regexp.MustCompile(`function\s+[A-Za-z0-9_$]+\(\{children:[A-Za-z0-9_$]+,open:[A-Za-z0-9_$]+,onOpenChange:[A-Za-z0-9_$]+,onOpenChangeComplete:[A-Za-z0-9_$]+,handle:[A-Za-z0-9_$]+,ownsHighlight:[A-Za-z0-9_$]+=!1,onHighlightExit:[A-Za-z0-9_$]+,searchQuery:[A-Za-z0-9_$]+,onSearchQueryChange:[A-Za-z0-9_$]+\}\)\{var _agNarrowMenu=`).MatchString(content)},
		{"desktop_portrait:iM", regexp.MustCompile(`function\s+[A-Za-z0-9_$]+\(\{asChild:[A-Za-z0-9_$]+,children:[A-Za-z0-9_$]+,openOnHover:[A-Za-z0-9_$]+,delay:[A-Za-z0-9_$]+,closeDelay:[A-Za-z0-9_$]+,handle:[A-Za-z0-9_$]+\}\)\{var\s+[A-Za-z0-9_$]+=[A-Za-z0-9_$]+\.useContext\([A-Za-z0-9_$]+\),_agNarrowMenu=`).MatchString(content)},
		{"desktop_portrait:bce", regexp.MustCompile(`var\s+[A-Za-z0-9_$]+=\["impression"\],[A-Za-z0-9_$]+=\(\{modelListFootnote:[A-Za-z0-9_$]+,footerExtra:[A-Za-z0-9_$]+\}\)=>\{var _agNarrowMenu=`).MatchString(content)},
		{"desktop_portrait:ece", strings.Contains(content, "__agComposerMenusPatch")},
		{"desktop_portrait:permissions_menu", regexp.MustCompile(`[A-Za-z0-9_$]+\.createElement\([A-Za-z0-9_$]+,\{side:[A-Za-z0-9_$]+,align:"end",offset:6,finalFocus:!1,className:"max-w-\[calc\(100vw-16px\)\]","data-testid":"permissions-menu",`).MatchString(content)},
		// Customizations store bridge
		{"customizations_store_bridge", strings.Contains(content, "__agCustomizationsStorePatch")},
		// External & large file open
		{"external_file_open:UXd", strings.Contains(content, "__agOpenExternalFilePatch")},
		{"external_file_open:UXd_reveal", strings.Contains(content, "`${g}-reveal`},d.label")},
		{"external_file_open:wve_sig", strings.Contains(content, "__agOpenLargeFilePatch")},
		{"external_file_open:wve_body", regexp.MustCompile(`_canOpen&&[A-Za-z0-9_$]+\.createElement\("button",\{type:"button",className:"mt-4 px-3\.5 py-1\.5 rounded-md bg-primary text-primary-foreground text-sm font-medium cursor-pointer"`).MatchString(content)},
		{"external_file_open:wve_c1", regexp.MustCompile(`[A-Za-z0-9_$]+\.createElement\([A-Za-z0-9_$]+,\{fileContents:[A-Za-z0-9_$]+,\s*fileUri:a,\s*customNotFoundView:`).MatchString(content)},
		{"external_file_open:wve_c2", regexp.MustCompile(`[A-Za-z0-9_$]+\.createElement\([A-Za-z0-9_$]+,\{fileContents:\{type:"error",\s*error:[A-Za-z0-9_$]+,vmNotRunning:[A-Za-z0-9_$]+==="VmNotRunning"\},fileUri:a,`).MatchString(content)},
		// Overview panel built-in Browser launcher
		{"overview_browser_launcher", strings.Contains(content, "__agOverviewBrowserPatch") && strings.Contains(content, `window.Android.openAgentBrowser(window.__AG_NATIVE_BRIDGE_TOKEN__||"")`)},
		// i18n catalog path normalization
		{"i18n_catalog_path", strings.Contains(content, "__agI18nCatalogPathPatch") && strings.Contains(content, `q.endsWith("/generated")`) && strings.Contains(content, "__agI18nAbsScriptSrcPatch")},
		// Terminal NOT_FOUND guard
		{"terminal_not_found", strings.Contains(content, "__agTerminalNotFoundPatch")},
		// Hybrid models
		{"hybrid_models:Xbe", strings.Contains(content, "__agHybridModelsPatch") && strings.Contains(content, `"local-hf-section-header"`) && strings.Contains(content, `group:{groupName:"Local",options:_localHfOpts}`) && !strings.Contains(content, `"Local HF"`)},
		{"hybrid_models:header_refresh_Obe", strings.Contains(content, `t&&H.createElement(Obe,{deferMenuFocus:!0})`) || strings.Contains(content, `t&&I.createElement(JBd,{deferMenuFocus:!0})`) || strings.Contains(content, `t&&I.createElement(LBd,{deferMenuFocus:!0})`)},
		{"hybrid_models:remote_desktop_byok", !strings.Contains(content, `"byok-remote-enable-row"`) && !strings.Contains(content, "openByokSettings") && !strings.Contains(content, "+ Use Android API Keys on Desktop...") && !strings.Contains(content, "or share Android API keys")},
		{"hybrid_models:remote_desktop_byok_modal", strings.Contains(content, `"byok-remote-configure-row"`) && strings.Contains(content, "+ Configure Desktop API Keys...") && strings.Contains(content, `"byok-remote-manage-btn"`)},
		{"hybrid_models:cloud_remote_filter", strings.Contains(content, "__agCloudRemoteByokFilterPatch") && (strings.Contains(content, "_agPms=Md()?.core.projectManagementService,") || strings.Contains(content, "_agPms=Od()?.core.projectManagementService,")) && strings.Contains(content, `fa.modelId==="gemini-pro-orchestrator-hybrid"))||fa.tagTitle==="Hybrid"`)},
		{"hybrid_models:cloud_remote_badge", strings.Contains(content, `"Local / Desktop only"`)},
		{"hybrid_models:cloud_remote_prop", strings.Contains(content, "isCloudRemote:_agIsCloudRemote,")},
		{"hybrid_models:row_label_wrap", strings.Contains(content, `className:"min-w-0 flex-1 text-sm text-left",title:ba,style:{display:"block",whiteSpace:"normal",overflow:"visible",overflowWrap:"anywhere",wordBreak:"break-word"}`)},
		{"hybrid_models:row_label_prof_strip", strings.Contains(content, `.replace(/^prof_[A-Za-z0-9_-]+::/,"")`)},
		{"byok_model_label_fmt", strings.Contains(content, "_agFmtModel=") && (strings.Contains(content, "_agFmtModel(E.label,E)") || strings.Contains(content, "_agFmtModel(M.label,M)"))},
		{"hybrid_models:locked_Ube", strings.Contains(content, `function Ube(a){var b=[];return{available:a.map(c=>({...c,options:c.options.filter(d=>d.disabled!==!0||!d.tagTitle?.trim()||d.isCustom||n_(d)||(typeof d.modelId==="string"&&d.modelId.indexOf("agy-byok::")===0)`) || strings.Contains(content, `function QBd(a){var b=[];return{available:a.map(c=>({...c,options:c.options.filter(d=>d.disabled!==!0||!d.tagTitle?.trim()||d.isCustom||uX(d)||(typeof d.modelId==="string"&&d.modelId.indexOf("agy-byok::")===0)`) || strings.Contains(content, `function SBd(a){var b=[];return{available:a.map(c=>({...c,options:c.options.filter(d=>d.disabled!==!0||!d.tagTitle?.trim()||d.isCustom||uX(d)||(typeof d.modelId==="string"&&d.modelId.indexOf("agy-byok::")===0)`)},
		// Hybrid orchestrator
		{"hybrid_orchestrator:rb", strings.Contains(content, `var _eo=["none","minimal","low","medium","high","xhigh","max"],`)},
		{"hybrid_orchestrator:sb", strings.Contains(content, `a.some(o=>o?.modelId?.includes("::effort=")))&&(b=sYc(a,b||{}))`) || strings.Contains(content, `a.some(o=>o?.modelId?.includes("::effort=")))&&(b=tOc(a,b||{}))`) || strings.Contains(content, `a.some(o=>o?.modelId?.includes("::effort=")))&&(b=vOc(a,b||{}))`)},
		{"hybrid_orchestrator:isVisible", strings.Contains(content, `isVisible(a){if(a==="orchestratorModel"||a==="orchestratorExecutorModel")return!0;`)},
		{"hybrid_orchestrator:o_", strings.Contains(content, `var _go=a.filter(g=>g&&g.modelId&&g.modelId.indexOf("agy-byok::")!==0);return _go.length>0?_pb(_go):(a.length>0?_pb(a):void 0)}`)},
		{"hybrid_orchestrator:t_", strings.Contains(content, "__agHybridOrchestratorPatch")},
		{"hybrid_orchestrator:Avd", strings.Contains(content, `var Avd=({rows:a,index:b,selected:c,defaultModelOption:d,onPick:f,defaultOption:g,submenuCollisionBoundary:h,hideThinkingEffort:k=!1,veKey:l,hybridMeta:_hm})=>`) || strings.Contains(content, `var SPc=({rows:a,index:b,selected:c,defaultModelOption:d,onPick:f,defaultOption:g,submenuCollisionBoundary:h,hideThinkingEffort:k=!1,veKey:l,hybridMeta:_hm})=>`) || strings.Contains(content, `var UPc=({rows:a,index:b,selected:c,defaultModelOption:d,onPick:f,defaultOption:g,submenuCollisionBoundary:h,hideThinkingEffort:k=!1,veKey:l,hybridMeta:_hm})=>`)},
		{"hybrid_orchestrator:zvd", strings.Contains(content, "window.__agOrchestratorBridge=_br;") && strings.Contains(content, "hideHeaderRefresh:g,")},
		{"hybrid_orchestrator:tbe_ctx", strings.Contains(content, "orchestratorExecutorOpt:_agExecOpt,hybridOrchEnabled:_agHybOn,orchestratorPick:t,contextWindow:u,hidePlanAndUsage:v,showModelQuota:x,isModePresetsActive:y}=p2()") || strings.Contains(content, "orchestratorExecutorOpt:_agExecOpt,hybridOrchEnabled:_agHybOn,orchestratorPick:y,contextWindow:A,hidePlanAndUsage:C,showModelQuota:z,")},
		{"hybrid_orchestrator:tbe_memo", strings.Contains(content, `xa=_agHybOn?"Hybrid":"Orchestrator",`) || strings.Contains(content, `ra=_agHybOn?"Hybrid":"Orchestrator",`)},
		{"hybrid_orchestrator:tbe_hybrid_quota", strings.Contains(content, `_agQS=P;if(_agHybOn&&G){`) || strings.Contains(content, `_agQS=S;if(_agHybOn&&L){`)},
		{"hybrid_orchestrator:pWd_hybrid_send_guard", strings.Contains(content, `Ecb=(0,H.useMemo)(()=>{if(q&&(dg||r))return!0;try{var _hc=null;`) || strings.Contains(content, `bf=(0,I.useMemo)(()=>{if(q&&(Ih||r))return!0;try{var _hc=null;`)},
		{"hybrid_orchestrator:Sbe_ctx", strings.Contains(content, "orchestratorExecutorValue:_agExecVal,orchestratorExecutorOpt:_agDefExecOpt,hybridOrchEnabled:_agHybOn,isCloudRemote:_agIsCloud,orchestratorPick:n,hasModelIcons:p,contextWindow:q}=p2()") || strings.Contains(content, "orchestratorExecutorValue:_agExecVal,orchestratorExecutorOpt:_agDefExecOpt,hybridOrchEnabled:_agHybOn,isCloudRemote:_agIsCloud,orchestratorPick:n,hasModelIcons:p,contextWindow:q,")},
		{"hybrid_orchestrator:Sbe_row", strings.Contains(content, "hybridMeta:_agHybMeta,")},
		{"hybrid_orchestrator:hybrid_off_row", strings.Contains(content, `className:"flex-1 min-w-0 text-sm text-left"},"Hybrid Orchestrator"),H.createElement("span",{className:"shrink-0 whitespace-nowrap opacity-60 text-xs"`) || strings.Contains(content, `className:"flex-1 min-w-0 text-sm text-left"},"Hybrid Orchestrator"),I.createElement("span",{className:"shrink-0 whitespace-nowrap opacity-60 text-xs"`)},
		{"hybrid_orchestrator:Avd_label_clamp", strings.Contains(content, "_agDl=o=>") && strings.Contains(content, "style:_agCl,title:x")},
		// Side Question insert
		{"side_question_insert", strings.Contains(content, "__agSideQuestionInsertPatch") &&
			strings.Contains(content, `_pr==="stacked"||_pr==="popover"`) &&
			strings.Contains(content, `_pr==="maximized"`)},
		// Desktop swipe
		{"desktop_swipe:RBe", strings.Contains(content, "__agDesktopSwipePatch")},
		{"desktop_swipe:Jb", strings.Contains(content, "Jb=RBe({left:!y||E||(ka||Ja&&aa)&&!k?void 0:{isOpen:k,setOpen:Pb},right:!(y&&ia&&Wa)||W&&k?void 0:{isOpen:aa,setOpen:Bb}})") || strings.Contains(content, "Cb=MIe({left:!x||D||(fa||kb&&aa)&&!h?void 0:{isOpen:h,setOpen:xb},right:!(x&&ca&&Ka)||Y&&h?void 0:{isOpen:aa,setOpen:Jb}})") || strings.Contains(content, "vb=OIe({left:!x||D||(fa||jb&&aa)&&!h?void 0:{isOpen:h,setOpen:ob},right:!(x&&ca&&Ka)||Y&&h?void 0:{isOpen:aa,setOpen:Jb}})")},
		{"desktop_swipe:kd", strings.Contains(content, `"data-testid":"side-panel-popover-backdrop"`)},
		// Settings menu swipe
		{"settings_menu_swipe:marker", strings.Contains(content, "__agSettingsMenuSwipePatch")},
		{"settings_menu_swipe:backdrop", strings.Contains(content, `"data-testid":"settings-menu-backdrop"`)},
		{"settings_menu_swipe:drawer", strings.Contains(content, `"data-testid":"settings-menu-drawer"`)},
		// Terminal mobile resize guard & hooks
		{"terminal_mobile:useAutoResize", strings.Contains(content, "__agTerminalMobilePatch")},
		{"terminal_mobile:pty_resize_guard", strings.Contains(content, "async resize(a,b){var c=e,d=e;try{if(!this.isDisposed&&a>=10&&b>=2&&(this.pendingResize={cols:a,rows:b},!this.resizeInFlight)){")},
		{"terminal_mobile:copy_hook", strings.Contains(content, `window.__agTerminalMobile&&typeof window.__agTerminalMobile.copyText==="function"`)},
		// Context & quota indicator
		{"context_indicator:K8d", strings.Contains(content, "__agContextIndicatorPatch")},
		{"context_indicator:ehd", strings.Contains(content, "contextUsageIndicator:xcb?H.createElement(P8d,{conversationId:d,currentModelConfig:Ba,quotaScope:Da}):void 0,") || strings.Contains(content, "contextUsageIndicator:seb?I.createElement(Z8d,{conversationId:d,currentModelConfig:") || strings.Contains(content, "contextUsageIndicator:seb?I.createElement(a9d,{conversationId:d,currentModelConfig:")},
		{"context_indicator:P8d", strings.Contains(content, `"data-testid":"context-usage-byok-note"`) && strings.Contains(content, "agy-ctx-popover") && strings.Contains(content, `_isLocalHf?"Local":"Custom API Key"`) && strings.Contains(content, `"data-testid":"context-usage-popover"`) && (strings.Contains(content, `function S8d({quotaScope:a,isMobSheet:_ms}){return N8d(a)?null:`) || strings.Contains(content, `function b9d({quotaScope:a,isMobSheet:_ms}){return WBd(a)?null:`) || strings.Contains(content, `function d9d({quotaScope:a,isMobSheet:_ms}){return YBd(a)?null:`))},
		{"context_indicator:DQ", strings.Contains(content, "_agNarrowPop=Kfc()<2,t=(VL()||(_agNarrowPop&&UL()))&&!m,") || strings.Contains(content, `_agNarrowPop=typeof window!=="undefined"&&window.innerWidth<640,t=(DM()||_agNarrowPop)&&!m,`) || strings.Contains(content, `_agNarrowPop=typeof window!=="undefined"&&window.innerWidth<640,t=(CM()||_agNarrowPop)&&!m,`)},
		{"context_indicator:H9", strings.Contains(content, `b?.store("contextUsageIndicatorEnabled",String(c));try{f(await d(H9(a,{contextUsageIndicatorEnabled:c})))}catch(_){f()}`) || strings.Contains(content, "b?.store(\"contextUsageIndicatorEnabled\",\nString(c));try{f(await d(W7(a,{contextUsageIndicatorEnabled:c})))}catch(_){f()}")},
		// Agent notifications
		{"agent_notifications:uae_send", strings.Contains(content, "__agAgentNotificationsPatch") && strings.Contains(content, "shouldShowNotification(a)") && strings.Contains(content, "shouldAllowForegroundNotification") && strings.Contains(content, "tag:a.id,data:a.payload")},
		{"agent_notifications:dnb_agent_finished", strings.Contains(content, `if((window.__agAgentNotifications?.isHostForeground?window.__agAgentNotifications.isHostForeground():(typeof document!=="undefined"&&document.visibilityState==="visible"&&document.hasFocus()))||l(p,Rn(t)??void 0))continue;f.cascadeDone&&g?.({soundFile:f.cascadeDone});`) || strings.Contains(content, `if((window.__agAgentNotifications?.isHostForeground?window.__agAgentNotifications.isHostForeground():(typeof document!=="undefined"&&document.visibilityState==="visible"&&document.hasFocus()))||l(p,go(t)??void 0))continue;f.cascadeDone&&g?.({soundFile:f.cascadeDone});`) || strings.Contains(content, `if((window.__agAgentNotifications?.isHostForeground?window.__agAgentNotifications.isHostForeground():(typeof document!=="undefined"&&document.visibilityState==="visible"&&document.hasFocus()))||l(p,fo(t)??void 0))continue;f.cascadeDone&&g?.({soundFile:f.cascadeDone});`)},
		{"agent_notifications:uae_clear", strings.Contains(content, "window.__agAgentNotifications?.clearForConversation?.(a)")},
		{"agent_notifications:dgb_inview", strings.Contains(content, "window.__agAgentNotifications?.isHostForeground?window.__agAgentNotifications.isHostForeground():")},
		{"agent_notifications:router_nav", strings.Contains(content, "window.__agAgentNotifications?.registerNavigator?.(WEe)") || strings.Contains(content, "window.__agAgentNotifications?.registerNavigator?.(QLe)") || strings.Contains(content, "window.__agAgentNotifications?.registerNavigator?.(SLe)")},
		{"agent_notifications:settings_screen", strings.Contains(content, `notificationsSettings:{feature:!0,applyAll:[{runtimeGating:{customFlag:"enable-notifications-settings"},feature:!0}]}`)},
		{"agent_notifications:eae_sound", strings.Contains(content, `window.__agAgentNotifications?.hasNativeBridge?.()||Qj(Pj(),"enable-notifications-settings")`) || strings.Contains(content, `window.__agAgentNotifications?.hasNativeBridge?.()||Lj().getExperimentEnabled("enable-notifications-settings")`)},
		// Negative / regression guards
		{"guard:no_drag_folders", !strings.Contains(content, "__agDragFoldersPatch")},
		{"guard:move_conversation_disabled", strings.Contains(content, "moveConversationToProject:{feature:{enabled:!1}")},
		// Default preferences (System theme + 12px font size)
		{"default_prefs:marker", strings.Contains(content, "__agDefaultPrefsPatch")},
		{"default_prefs:theme_system", strings.Contains(content, `userSettings?.themeMode;return a!=null&&a!==0?a:3}`)},
		{"default_prefs:font_size_12", (strings.Contains(content, `sad=1,E$c=12;`) && strings.Contains(content, `h=Ul(ij.FONT_SIZE)??12,`) && strings.Contains(content, `q=Ul(ij.FONT_SIZE)??12,`)) || (strings.Contains(content, `g1c=1,s0c=12;`) && strings.Contains(content, `h=Nl(mj.FONT_SIZE)??12,`) && strings.Contains(content, `q=Nl(mj.FONT_SIZE)??12,`)) || (strings.Contains(content, `uad=1,G$c=12;`) && strings.Contains(content, `h=Tl(ij.FONT_SIZE)??12,`) && strings.Contains(content, `q=Tl(ij.FONT_SIZE)??12,`))},
		// Touch Vibration & Keep Screen On native General settings toggles (unified Vyd)
		{"general:touch_haptics_setting", strings.Contains(content, "__agTouchHapticsSettingPatch") && strings.Contains(content, `"Touch & Haptics"`) && strings.Contains(content, `"Touch Vibration"`) && strings.Count(content, `,_agHapticsSection,`) == 1},
		{"general:keep_screen_on_setting", strings.Contains(content, "__agKeepScreenOnSettingPatch") && strings.Contains(content, `"Screen"`) && strings.Contains(content, `"Keep Screen On"`) && strings.Count(content, `,_agScreenSection,`) == 1},
		// Paragrav UI branding & wing-emblem SVG logo guards
		{"paragrav_branding", strings.Contains(content, "__agParagravBrandPatch")},
		{"paragrav_branding:jz_logo", !strings.Contains(content, "M144.248 149.062") && strings.Contains(content, paragravLogoPath)},
		{"paragrav_branding:d9a_logo", !strings.Contains(content, "M175.277 181.636")},
		{"paragrav_branding:X8a_logo", !strings.Contains(content, "clip0_6153_71") && strings.Contains(content, "pg_grad_t") && strings.Contains(content, paragravLogoBotPath)},
		{"paragrav_branding:tight_viewbox", strings.Count(content, `viewBox:"`+paragravLogoViewBox+`"`) == 3},
		{"paragrav_branding:logo_sizes", (strings.Contains(content, `className:"w-16 h-16 text-foreground"},H.createElement("div",{"data-testid":"onboarding-logo",`) &&
			strings.Contains(content, `H.createElement(X8a,{className:"shrink-0 mx-2",style:{width:"24px",height:"24px"}})`) &&
			strings.Contains(content, `"data-testid":"sidebar-header-logo"},a==="antigravity"?H.createElement(jz,{size:20}):`) &&
			strings.Contains(content, `"data-testid":"app-icon-new-conversation-button",className:"shrink-0 pl-2 pr-1.5 mr-1 flex items-center text-secondary-foreground hover:text-foreground focus-visible:text-foreground transition-colors cursor-pointer"},H.createElement(jz,{size:26})`)) ||
			(strings.Contains(content, `className:"w-16 h-16 text-foreground"},I.createElement("div",{"data-testid":"onboarding-logo",`) &&
				strings.Contains(content, `I.createElement(M$a,{className:"shrink-0 mx-2",style:{width:"24px",height:"24px"}})`) &&
				strings.Contains(content, `"data-testid":"sidebar-header-logo"},a==="antigravity"?I.createElement(Gz,{size:20}):`)) ||
			(strings.Contains(content, `className:"w-16 h-16 text-foreground"},I.createElement("div",{"data-testid":"onboarding-logo",`) &&
				strings.Contains(content, `I.createElement(P$a,{className:"shrink-0 mx-2",style:{width:"24px",height:"24px"}})`) &&
				strings.Contains(content, `"data-testid":"sidebar-header-logo"},a==="antigravity"?I.createElement(Fz,{size:20}):`) &&
				strings.Contains(content, `"data-testid":"app-icon-new-conversation-button",className:"shrink-0 pl-2 pr-1.5 mr-1 flex items-center text-secondary-foreground hover:text-foreground focus-visible:text-foreground transition-colors cursor-pointer"},I.createElement(Fz,{size:26})`))},
		// Disable Open in New Tab
		{"disable_open_in_new_tab:window_nav", strings.Contains(content, "__agDisableOpenInNewTabPatch") && !strings.Contains(content, "supportsNewBrowserTab:!0")},
		{"disable_open_in_new_tab:conversation_menu", !strings.Contains(content, `"conversation-open-in-new-tab-menu-item"`)},
		{"disable_open_in_new_tab:shortcuts", (strings.Contains(content, `var GSc=[]`) || strings.Contains(content, `var gyd=[]`) || strings.Contains(content, `var ISc=[]`)) && !strings.Contains(content, `"conversation.openInNewTab"`)},
		{"disable_open_in_new_tab:media_menu", strings.Contains(content, `h=h.runtimeEnvironment?.host;var n=!1,`) || strings.Contains(content, `h=h.runtimeEnvironment?.host;var p=!1,`)},
		// Embedded Settings screens for Engine, Catalogue & Remote
		{"embedded_settings:marker", strings.Contains(content, "__agEmbeddedSettingsScreensPatch")},
		{"embedded_settings:registry", strings.Contains(content, `{screen:"Engine",section:"preferences"}`) && strings.Contains(content, `{screen:"Catalogue",section:"agent"}`) && strings.Contains(content, `{screen:"Remote",section:"system"}`)},
		{"embedded_settings:icons", strings.Contains(content, `case "Account":return"person";`) && strings.Contains(content, `case "Engine":return"deployed_code";`) && strings.Contains(content, `case "Catalogue":return"apps";`) && strings.Contains(content, `case "Remote":return"computer";`)},
		{"embedded_settings:screens", strings.Contains(content, `function _AgAccountSettingsScreen(`) && strings.Contains(content, `function _AgEngineSettingsScreen(`) && strings.Contains(content, `function _AgCatalogueSettingsScreen(`) && strings.Contains(content, `function _AgRemoteSettingsScreen(`) && strings.Contains(content, `"settings-account-screen"`) && strings.Contains(content, `"settings-engine-screen"`) && strings.Contains(content, `"settings-catalogue-screen"`) && strings.Contains(content, `"settings-remote-screen"`)},
		{"embedded_settings:section_wrapper", secComp != "" &&
			strings.Contains(content, fmt.Sprintf(`.createElement(%s,{title:"Account",description:"Manage your plan, credentials, and account connections."},`, secComp)) &&
			strings.Contains(content, fmt.Sprintf(`.createElement(%s,{title:"Engine",description:"Switch between Antigravity and OpenCode, manage binaries, and sync BYOK / Local AI."},`, secComp)) &&
			strings.Contains(content, fmt.Sprintf(`.createElement(%s,{title:"Catalogue",description:"Install community plugins, agent skills, and MCP servers directly into ~/.gemini/config"},`, secComp)) &&
			strings.Contains(content, fmt.Sprintf(`.createElement(%s,{title:"Remote",description:"Switch between Android and Desktop workspaces or pair a Desktop PC."},`, secComp))},
		{"embedded_settings:desktop_and_mobile", (strings.Contains(content, `c==="Engine"&&H.createElement(_AgEngineSettingsScreen,`) && strings.Contains(content, `c==="Catalogue"&&H.createElement(_AgCatalogueSettingsScreen,`) && strings.Contains(content, `c==="Remote"&&H.createElement(_AgRemoteSettingsScreen,`) && strings.Contains(content, `case "Engine":return H.createElement(_AgEngineSettingsScreen,`) && strings.Contains(content, `case "Catalogue":return H.createElement(_AgCatalogueSettingsScreen,`) && strings.Contains(content, `case "Remote":return H.createElement(_AgRemoteSettingsScreen,`)) || (strings.Contains(content, `d==="Engine"&&I.createElement(_AgEngineSettingsScreen,`) && strings.Contains(content, `d==="Catalogue"&&I.createElement(_AgCatalogueSettingsScreen,`) && strings.Contains(content, `d==="Remote"&&I.createElement(_AgRemoteSettingsScreen,`) && strings.Contains(content, `case "Engine":return I.createElement(_AgEngineSettingsScreen,`) && strings.Contains(content, `case "Catalogue":return I.createElement(_AgCatalogueSettingsScreen,`) && strings.Contains(content, `case "Remote":return I.createElement(_AgRemoteSettingsScreen,`))},
		{"embedded_settings:nav_bridge", strings.Count(content, `window.__agSettingsNavigateScreen=_fn;`) == 2},
		{"embedded_settings:nav_bridge_var_decl", !strings.Contains(content, "[C,r.replace]);E=") && (!strings.Contains(content, "A?y?.slice(10):void 0,F=E?") || strings.Contains(content, "[C,r.replace]);var E=A?y?.slice(10):void 0,"))},
		{"embedded_settings:hook_safe", (strings.Contains(content, `var _agIsMob=VL();(0,H.useEffect)(()=>{if(_agIsMob)return;`) && !strings.Contains(content, `if(VL())return;`)) || (strings.Contains(content, `var _agIsMob=DM();(0,I.useEffect)(()=>{if(_agIsMob)return;`) && !strings.Contains(content, `if(DM())return;`)) || (strings.Contains(content, `var _agIsMob=CM();(0,I.useEffect)(()=>{if(_agIsMob)return;`) && !strings.Contains(content, `if(CM())return;`))},
	}

	var failed []string
	for _, c := range checks {
		if !c.ok {
			failed = append(failed, c.name)
		}
	}
	failed = append(failed, VerifyGroupByPersistence(content)...)
	failed = append(failed, VerifyAmbientGlassTheme(content)...)
	failed = append(failed, VerifyOverlayScrollbarClipping(content)...)
	failed = append(failed, VerifyTokenRateIndicator(content)...)
	failed = append(failed, VerifyAutoTitleDisplay(content)...)
	return failed
}

// PatchMainContent applies all canonical main.js patches in order and verifies
// every required assertion fail-closed.
func PatchMainContent(content string) (string, bool, error) {
	anyMod := false
	if strings.Contains(content, "\r\n") {
		content = strings.ReplaceAll(content, "\r\n", "\n")
		anyMod = true
	}

	for _, p := range CanonicalMainPatches() {
		var mod bool
		content, mod = p.Apply(content)
		if mod {
			anyMod = true
		}
	}

	if failed := VerifyPatchedContent(content); len(failed) > 0 {
		return content, anyMod, fmt.Errorf(
			"[web-patch] FATAL: verification failed for %d check(s): %s",
			len(failed), strings.Join(failed, ", "),
		)
	}
	return content, anyMod, nil
}

// PatchMainFile reads filePath, applies all 26 patches, verifies fail-closed,
// and writes the modified content back to filePath if any patch modified it.
func PatchMainFile(filePath string) error {
	info, err := os.Stat(filePath)
	if err != nil || info.IsDir() {
		return fmt.Errorf("[web-patch] file not found: %s", filePath)
	}
	raw, err := os.ReadFile(filePath)
	if err != nil {
		return fmt.Errorf("[web-patch] read %s: %w", filePath, err)
	}
	patched, modified, err := PatchMainContent(string(raw))
	if err != nil {
		return err
	}
	if modified {
		tmpF, err := os.CreateTemp(filepath.Dir(filePath), ".main_patch_*")
		if err != nil {
			return fmt.Errorf("[web-patch] create temp %s: %w", filePath, err)
		}
		tmpPath := tmpF.Name()
		if _, err := tmpF.WriteString(patched); err != nil {
			_ = tmpF.Close()
			_ = os.Remove(tmpPath)
			return fmt.Errorf("[web-patch] write temp %s: %w", tmpPath, err)
		}
		if err := tmpF.Close(); err != nil {
			_ = os.Remove(tmpPath)
			return fmt.Errorf("[web-patch] close temp %s: %w", tmpPath, err)
		}
		_ = os.Chmod(tmpPath, 0o644)
		if err := os.Rename(tmpPath, filePath); err != nil {
			_ = os.Remove(tmpPath)
			return fmt.Errorf("[web-patch] rename %s: %w", filePath, err)
		}
	}
	return nil
}
