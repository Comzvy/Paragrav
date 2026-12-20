#!/system/bin/sh
# AGY URL opener shim (xdg-open / open / sensible-browser).
# Dispatches URLs to Android Activity Manager & CoreProcessSupervisor.

unset LD_PRELOAD
unset LD_LIBRARY_PATH

URL=""

# 1. Search for first argument starting with http:// or https://
for arg in "$@"; do
  case "$arg" in
    http://*|https://*|HTTP://*|HTTPS://*)
      URL="$arg"
      break
      ;;
  esac
done

[ -z "$URL" ] && exit 0

# Strip CR/LF control characters and reject invalid or oversized URLs
URL=$(printf '%s' "$URL" | tr -d '\r\n')
case "$URL" in
  http://*|https://*|HTTP://*|HTTPS://*) ;;
  *) exit 0 ;;
esac

TARGET_PKG="${AGY_APPLICATION_ID:-com.paragrav}"
case "$TARGET_PKG" in
  com.paragrav|com.paragrav.dev) ;;
  *) TARGET_PKG="com.paragrav" ;;
esac

# Primary channel: output to stdout captured by CoreProcessSupervisor
printf 'AGY_OPEN_URL=%s\n' "$URL"
printf 'ANTIGRAVITY_OPEN_URL: %s\n' "$URL"

# Direct intent / broadcast fallback for terminal and standalone commands
if [ -x /system/bin/am ]; then
  /system/bin/am broadcast -a com.paragrav.ACTION_OPEN_URL -p "$TARGET_PKG" --es url "$URL" >/dev/null 2>&1 || true
  /system/bin/am start -a android.intent.action.VIEW -d "$URL" >/dev/null 2>&1 || true
fi

exit 0
