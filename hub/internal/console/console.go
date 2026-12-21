// Package console serves the embedded UI. It has no agent RPC access. Browsers
// send the relevant Bearer to the same Admin and MCP handlers as other clients.
package console

import (
	"embed"
	"encoding/json"
	"io/fs"
	"net/http"
	"strings"
	"time"

	sdkauth "github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/revmcp/revmcp/hub/internal/channel"
	"github.com/revmcp/revmcp/hub/internal/config"
	"github.com/revmcp/revmcp/hub/internal/policy"
	"github.com/revmcp/revmcp/hub/internal/registry"
	"github.com/revmcp/revmcp/proto"
)

//go:embed dist
var assets embed.FS

type target struct {
	Channel      string     `json:"channel"`
	ID           string     `json:"target_id"`
	Hostname     string     `json:"hostname"`
	Arch         string     `json:"arch"`
	Mode         proto.Mode `json:"mode"`
	Version      string     `json:"version"`
	Protocol     int        `json:"protocol"`
	FileTransfer bool       `json:"file_transfer"`
	Connected    string     `json:"connected_at"`
	Expires      time.Time  `json:"enrollment_expires_at"`
}

type overview struct {
	Version  string                    `json:"version"`
	Protocol proto.VersionRange        `json:"protocol"`
	Profiles map[string]channel.Policy `json:"profiles"`
	Channels []channel.Detail          `json:"channels"`
	Targets  []target                  `json:"targets"`
}

// Register mounts a same-origin console. No secret, cookie, or authentication
// decision is embedded into the static files or retained between page loads.
func Register(mux *http.ServeMux, version string, policies config.ChannelsConfig, store *channel.Store, reg *registry.Registry, admin, bearer sdkauth.TokenVerifier, allowInsecureHTTP bool) {
	sub, err := fs.Sub(assets, "dist")
	if err != nil {
		panic(err)
	}
	ui := http.NewServeMux()
	ui.Handle("GET /", http.FileServerFS(sub))
	// Only this public switch is needed before login. Never serialize the
	// management configuration, which includes credential metadata.
	ui.HandleFunc("GET /api/settings", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, map[string]bool{"allow_insecure_http": allowInsecureHTTP})
	})
	adminOnly := sdkauth.RequireBearerToken(admin, &sdkauth.RequireBearerTokenOptions{AllowMissingExpiration: true, Scopes: []string{policy.ScopeAdmin}})
	ui.Handle("GET /api/overview", adminOnly(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		data := overview{Version: version, Protocol: proto.SupportedVersions(), Profiles: make(map[string]channel.Policy), Targets: []target{}}
		for name := range policies.Profiles {
			if p, err := policies.Resolve(name, config.IssuePolicy{}); err == nil {
				data.Profiles[name] = p
			}
		}
		data.Channels = store.List()
		connections := reg.ByChannel()
		for i := range data.Channels {
			c := &data.Channels[i]
			entries := connections[c.ChannelID]
			c.Targets = registry.TargetIDs(entries)
			for _, entry := range entries {
				info := entry.Info
				data.Targets = append(data.Targets, target{
					Channel: c.Name, ID: info.TargetID, Hostname: info.Hostname,
					Arch: info.Arch, Mode: info.Mode, Version: info.Version, Protocol: info.NegotiatedProtocol,
					FileTransfer: info.FileTransferVersion == proto.FileTransferVersion,
					Connected:    entry.ConnectionTime(), Expires: entry.EnrollmentExpiresAt,
				})
			}
		}
		writeJSON(w, data)
	})))
	ui.Handle("GET /api/access", sdkauth.RequireBearerToken(bearer, nil)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		info := sdkauth.TokenInfoFromContext(r.Context())
		writeJSON(w, map[string]any{"channel": info.UserID, "scopes": info.Scopes, "expires_at": info.Expiration, "version": version, "protocol": proto.SupportedVersions()})
	})))
	handler := http.StripPrefix("/console", ui)
	mux.Handle("/console/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; img-src 'self'; frame-ancestors 'none'; form-action 'none'; base-uri 'none'")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		if r.URL.Path != "/console/" && strings.HasSuffix(r.URL.Path, "/") {
			http.NotFound(w, r)
			return
		}
		handler.ServeHTTP(w, r)
	}))
}

func writeJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(value)
}
