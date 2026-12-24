package core

import (
	"net/url"
	"testing"

	"github.com/oviron/flint/internal/cores"
	"github.com/oviron/flint/internal/ingest"
)

// Every line takes a server whose download goes through another one, as the
// import writes it.
func TestDownloadSettingsAreTaken(t *testing.T) {
	const key = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAk"
	for name, c := range map[string]struct{ security, download string }{
		"tls":             {"security=tls&sni=s.example&fp=firefox&alpn=h2", `{"address":"d.example","port":443,"network":"xhttp","security":"tls","tlsSettings":{"alpn":["h2"],"serverName":"d.example","fingerprint":"chrome"},"xhttpSettings":{"path":"/d"}}`},
		"reality to none": {"security=reality&sni=s.example&fp=chrome&pbk=" + key, `{"address":"d.example","port":80,"network":"xhttp","security":"none"}`},
		"tls to reality":  {"security=tls&sni=s.example", `{"address":"d.example","port":443,"network":"xhttp","security":"reality","realitySettings":{"serverName":"r.example","publicKey":"` + key + `"}}`},
	} {
		link := "vless://b831381d-6324-4d53-ad4f-8cda48b30811@u.example:443?type=xhttp&path=%2Fu&mode=auto&" + c.security + "&extra=" + url.QueryEscape(`{"downloadSettings":`+c.download+`}`) + "#x"
		server, err := ingest.Parse(link)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		server.Proxy["name"] = "x"
		if _, err := parseProxy(server.Proxy); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		leg := server.Proxy["xhttp-opts"].(map[string]any)["download-settings"].(map[string]any)
		if name == "tls" && cores.Self().Line == cores.Mainline && leg["client-fingerprint"] != "chrome" {
			t.Errorf("mainline runs the download with %v", leg["client-fingerprint"])
		}
	}
}
