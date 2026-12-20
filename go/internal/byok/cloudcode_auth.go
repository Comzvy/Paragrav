package byok

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"strings"
)

// DeriveCloudCodePathToken derives a per-boot 128-bit URL path segment token
// (`k<32-hex>`) from the 256-bit gateway token using domain-separated SHA-256.
// This authenticates local `language_server` requests to `/cloudcode/*` without
// exposing the raw gateway token in CLI arguments or URLs.
func DeriveCloudCodePathToken(gatewayToken string) string {
	trimmed := strings.TrimSpace(gatewayToken)
	if trimmed == "" {
		return ""
	}
	sum := sha256.Sum256([]byte("cloudcode:" + trimmed))
	return "k" + hex.EncodeToString(sum[:16])
}

// BuildCloudCodeEndpointURL constructs the local loopback `/cloudcode` endpoint
// URL for `language_server`, embedding the derived path token when a gateway
// token is active and optional cache-busting epoch (`/s<epoch>`).
func BuildCloudCodeEndpointURL(gwPort int, gatewayToken string, epoch int) string {
	pathToken := DeriveCloudCodePathToken(gatewayToken)
	switch {
	case pathToken != "" && epoch > 0:
		return fmt.Sprintf("http://127.0.0.1:%d/cloudcode/%s/s%d", gwPort, pathToken, epoch)
	case pathToken != "":
		return fmt.Sprintf("http://127.0.0.1:%d/cloudcode/%s", gwPort, pathToken)
	case epoch > 0:
		return fmt.Sprintf("http://127.0.0.1:%d/cloudcode/s%d", gwPort, epoch)
	default:
		return fmt.Sprintf("http://127.0.0.1:%d/cloudcode", gwPort)
	}
}

// StripAndValidateCloudCodePath checks whether rawPath begins with
// `/cloudcode/<expectedPathToken>` (constant-time) and returns the path with
// that token segment stripped so HybridProxyServer receives `/cloudcode/...`.
func StripAndValidateCloudCodePath(rawPath, rawEscapedPath, expectedPathToken string) (string, string, bool) {
	if expectedPathToken == "" {
		return rawPath, rawEscapedPath, false
	}
	const prefix = "/cloudcode/"
	if !strings.HasPrefix(rawPath, prefix) {
		return rawPath, rawEscapedPath, false
	}
	rest := rawPath[len(prefix):]
	seg := rest
	remainder := ""
	if slash := strings.IndexByte(rest, '/'); slash >= 0 {
		seg = rest[:slash]
		remainder = rest[slash:]
	}
	if subtle.ConstantTimeCompare([]byte(seg), []byte(expectedPathToken)) != 1 {
		return rawPath, rawEscapedPath, false
	}
	strippedPath := "/cloudcode" + remainder
	strippedRaw := ""
	if rawEscapedPath != "" {
		if strings.HasPrefix(rawEscapedPath, prefix) {
			escRest := rawEscapedPath[len(prefix):]
			if slash := strings.IndexByte(escRest, '/'); slash >= 0 {
				strippedRaw = "/cloudcode" + escRest[slash:]
			} else {
				strippedRaw = "/cloudcode"
			}
		} else {
			strippedRaw = strippedPath
		}
	}
	return strippedPath, strippedRaw, true
}
