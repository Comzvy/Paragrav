package byok

import (
	"net/http"
	"time"
)

func testAuthedClient(proxy *HybridProxyServer) *http.Client {
	return authedClient(proxy.AuthToken())
}

func testClientTimeout() time.Duration { return 5 * time.Second }
