package auth

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"

	sdkauth "github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/revmcp/revmcp/hub/internal/channel"
)

const extraKeyChannelID = "channel_id"

func ChannelID(info *sdkauth.TokenInfo) string {
	if info == nil {
		return ""
	}
	id, _ := info.Extra[extraKeyChannelID].(string)
	return id
}

// NewChannelBearerVerifier accepts only current MCP channel credentials.
func NewChannelBearerVerifier(store *channel.Store) sdkauth.TokenVerifier {
	return func(_ context.Context, token string, _ *http.Request) (*sdkauth.TokenInfo, error) {
		record, expiry, err := store.Verify(token, channel.MCP)
		if err != nil {
			return nil, sdkauth.ErrInvalidToken
		}
		return &sdkauth.TokenInfo{
			UserID: record.Name, Expiration: expiry, Scopes: slices.Clone(record.Policy.MCPScopes),
			Extra: map[string]any{
				extraKeyChannelID:      record.ID,
				"currentGrant":         func() bool { return store.SameMCPGrant(record) },
				ExtraKeyAllowedTargets: []string{record.Policy.Target},
			},
		}, nil
	}
}

// WithSuperBearer extends only the aggregate MCP endpoint, never console login.
func WithSuperBearer(store *channel.Store, normal sdkauth.TokenVerifier) sdkauth.TokenVerifier {
	return func(ctx context.Context, token string, r *http.Request) (*sdkauth.TokenInfo, error) {
		if r.URL.Path == "/mcp" && strings.HasPrefix(token, "revmcp-super-v1.") {
			access := store.VerifySuper(token)
			if access == nil {
				return nil, sdkauth.ErrInvalidToken
			}
			return &sdkauth.TokenInfo{UserID: "super:mcp", Scopes: []string{"read"}, Extra: map[string]any{"super": access}}, nil
		}
		return normal(ctx, token, r)
	}
}

func Super(info *sdkauth.TokenInfo) *channel.SuperAccess {
	if info == nil {
		return nil
	}
	access, _ := info.Extra["super"].(*channel.SuperAccess)
	return access
}

// CurrentGrant lets transfers check rotation without keeping bearer secrets.
func CurrentGrant(info *sdkauth.TokenInfo, target, channelID string, upload bool) func() bool {
	if access := Super(info); access != nil {
		name, _, _ := strings.Cut(target, "/")
		var grantID string
		if upload {
			d, err := access.Resolve(name)
			if err != nil || d.ExecutionGrantID == "" || (!slices.Contains(d.MCPScopes, "exec:full") && !slices.Contains(d.MCPScopes, "exec:session")) {
				return nil
			}
			grantID = d.ExecutionGrantID
		}
		return func() bool {
			d, err := access.Resolve(name)
			return err == nil && d.ChannelID == channelID && (!upload || d.ExecutionGrantID == grantID)
		}
	}
	check, _ := info.Extra["currentGrant"].(func() bool)
	return check
}

func ResolveTarget(info *sdkauth.TokenInfo, target string) (*sdkauth.TokenInfo, string, error) {
	access := Super(info)
	if access == nil {
		return info, target, nil
	}
	name, id, ok := strings.Cut(target, "/")
	if !ok || !channel.ValidName(id) {
		return info, target, fmt.Errorf("use channel/target_id from list_targets")
	}
	d, err := access.Resolve(name)
	if err != nil {
		return info, target, err
	}
	return &sdkauth.TokenInfo{UserID: info.UserID, Scopes: d.MCPScopes, Extra: map[string]any{
		extraKeyChannelID: d.ChannelID, ExtraKeyAllowedTargets: []string{d.Target},
	}}, id, nil
}
