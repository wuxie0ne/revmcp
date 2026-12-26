package admin

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	sdkauth "github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/revmcp/revmcp/hub/internal/channel"
	"github.com/revmcp/revmcp/hub/internal/config"
	"github.com/revmcp/revmcp/hub/internal/policy"
	"github.com/revmcp/revmcp/hub/internal/registry"
)

type IssueChannel struct {
	Name    string             `json:"name"`
	Profile string             `json:"profile,omitempty"`
	Policy  config.IssuePolicy `json:"policy"`
}

func (h *Handler) RegisterRoutes(mux *http.ServeMux, verifier sdkauth.TokenVerifier, policies config.ChannelsConfig) {
	adminAuth := sdkauth.RequireBearerToken(verifier, &sdkauth.RequireBearerTokenOptions{
		AllowMissingExpiration: true,
		Scopes:                 []string{policy.ScopeAdmin},
	})
	add := func(pattern string, handler http.HandlerFunc) {
		mux.Handle(pattern, adminAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			handler(w, r)
		})))
	}

	add("GET /admin/super-mcp", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, h.channels.SuperStatus())
	})
	add("POST /admin/super-mcp", h.changeSuper)
	add("POST /admin/channels", func(w http.ResponseWriter, r *http.Request) {
		var issue IssueChannel
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&issue); err != nil {
			writeJSONError(w, http.StatusBadRequest, "invalid issuance request")
			return
		}
		resolved, err := policies.Resolve(issue.Profile, issue.Policy)
		var detail channel.Detail
		if err == nil {
			detail, err = h.channels.Issue(issue.Name, resolved)
		}
		h.channelResponse(w, r, "issue", issue.Name, detail.ChannelID, "", http.StatusCreated, detail, err)
	})
	add("GET /admin/channels", func(w http.ResponseWriter, _ *http.Request) {
		details := h.channels.List()
		connections := h.registry.ByChannel()
		for i := range details {
			details[i].Targets = registry.TargetIDs(connections[details[i].ChannelID])
		}
		writeJSON(w, http.StatusOK, details)
	})
	add("GET /admin/channels/{channel}", h.getChannel(false, ""))
	add("POST /admin/channels/{channel}/reveal", h.getChannel(true, ""))
	add("POST /admin/channels/{channel}/reveal/mcp", h.getChannel(true, channel.MCP))
	add("POST /admin/channels/{channel}/{operation}/{kind}", h.changeCredential)
	add("DELETE /admin/channels/{channel}", h.deleteChannel)
	add("POST /admin/channels/{channel}/targets/{target_id}/shutdown", h.kickChannelTarget)
	add("POST /admin/targets/expired/shutdown", h.kickExpiredTargets)
}

func (h *Handler) getChannel(reveal bool, kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("channel")
		detail, err := h.channels.Get(name, reveal, kind)
		if err == nil {
			detail.Targets = registry.TargetIDs(h.registry.ListIn(detail.ChannelID, "", ""))
		}
		operation := "get"
		if reveal {
			operation = "reveal"
		}
		h.channelResponse(w, r, operation, name, detail.ChannelID, kind, http.StatusOK, detail, err)
	}
}

func (h *Handler) changeCredential(w http.ResponseWriter, r *http.Request) {
	name, kind, operation := r.PathValue("channel"), r.PathValue("kind"), r.PathValue("operation")
	if operation != "rotate" && operation != "revoke" {
		writeJSONError(w, http.StatusNotFound, "unknown channel operation")
		return
	}
	detail, err := h.channels.Change(name, kind, operation == "rotate")
	h.channelResponse(w, r, operation, name, detail.ChannelID, kind, http.StatusOK, detail, err)
}

func (h *Handler) deleteChannel(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("channel")
	var callers []registry.Caller
	id, err := h.channels.Delete(name, func(id string) {
		callers = h.registry.Detach(id)
	})
	for _, caller := range callers {
		_ = caller.Close()
	}
	h.channelResponse(w, r, "delete", name, id, "", http.StatusOK, map[string]string{"deleted": name}, err)
}

func (h *Handler) kickChannelTarget(w http.ResponseWriter, r *http.Request) {
	id, ok := h.channels.ID(r.PathValue("channel"))
	if !ok {
		writeChannelError(w, channel.ErrNotFound)
		return
	}
	h.shutdownTarget(w, r, id)
}

func (h *Handler) channelResponse(w http.ResponseWriter, r *http.Request, operation, name, channelID, kind string, status int, value any, err error) {
	info := sdkauth.TokenInfoFromContext(r.Context())
	args := map[string]any{"channel": name, "kind": kind}
	if err != nil {
		h.auditEvent(newTraceID(), info, channelID, "", "admin.channel."+operation, args, "deny", "channel operation rejected", time.Duration(0))
		writeChannelError(w, err)
		return
	}
	h.auditEvent(newTraceID(), info, channelID, "", "admin.channel."+operation, args, "allow", "completed", time.Duration(0))
	writeJSON(w, status, value)
}

func writeChannelError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, channel.ErrExists), errors.Is(err, channel.ErrSuperChanged):
		writeJSONError(w, http.StatusConflict, err.Error())
	case errors.Is(err, channel.ErrInvalid):
		writeJSONError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, channel.ErrNotFound):
		writeJSONError(w, http.StatusNotFound, err.Error())
	default:
		writeJSONError(w, http.StatusInternalServerError, "channel state operation failed")
	}
}

func (h *Handler) changeSuper(w http.ResponseWriter, r *http.Request) {
	var input channel.SuperChange
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	decoder.DisallowUnknownFields()
	info := sdkauth.TokenInfoFromContext(r.Context())
	args := map[string]any{}
	tool := "admin.super_mcp"
	var result channel.SuperStatus
	err := channel.ErrInvalid
	if decoder.Decode(&input) == nil && decoder.Decode(new(any)) == io.EOF {
		switch input.Action {
		case "issue", "rotate", "disable", "grant", "withdraw":
			tool += "." + input.Action
			if input.Action == "grant" && channel.ValidName(input.Channel) {
				args["channel"] = input.Channel
			}
			result, err = h.channels.ChangeSuper(input)
		}
	}
	if err != nil {
		h.auditEvent(newTraceID(), info, "", "", tool, args, "deny", "operation rejected", 0)
		writeChannelError(w, err)
		return
	}
	grant := result.ExecutionGrant
	if grant == nil {
		grant = result.Ended
	}
	var channelID string
	if grant != nil {
		channelID = grant.ChannelID
		args["grant"] = grant
	}
	h.auditEvent(newTraceID(), info, channelID, "", tool, args, "allow", "completed", 0)
	writeJSON(w, http.StatusOK, result)
}
