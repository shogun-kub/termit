package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/shogun-kub/termit/internal/cred"
	"github.com/shogun-kub/termit/internal/mn/secret"
	"github.com/shogun-kub/termit/internal/mn/store"
	"github.com/shogun-kub/termit/internal/mn/sub"
	"github.com/shogun-kub/termit/internal/proto"
)

// subscription serves GET /sub/{token} and GET /sub/{token}/json.
//
// The token in the path is a capability: it names one node's list and nothing else. A wrong or unknown
// token gets the same answer, so a guesser learns nothing from the difference.
func (h *Handler) subscription(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimSpace(r.PathValue("token"))
	jsonFormat := strings.HasSuffix(r.URL.Path, "/json")

	if !h.subsrc.allow(sourceIP(r)) {
		writeProblem(w, http.StatusTooManyRequests, proto.NewProblem(http.StatusTooManyRequests,
			proto.CodeRateLimited, "Too Many Requests", "too many subscription requests; wait and retry"))
		return
	}
	if token == "" || !h.subs.allow(token) {
		writeProblem(w, http.StatusTooManyRequests, proto.NewProblem(http.StatusTooManyRequests,
			proto.CodeRateLimited, "Too Many Requests", "too many subscription requests; wait and retry"))
		return
	}

	owner, err := h.opts.Store.UVBySubTokenHash(r.Context(), secret.Digest(token))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeProblem(w, http.StatusNotFound, proto.NewProblem(http.StatusNotFound,
				"subscription_not_found", "Not Found", "no subscription for this token"))
			return
		}
		h.opts.Logger.Error("subscription lookup", "err", err)
		writeProblem(w, http.StatusInternalServerError, proto.NewProblem(http.StatusInternalServerError,
			proto.CodeInternal, "Internal Server Error", "the server could not read the subscription"))
		return
	}

	// A subscription is a member's list. A pending node has not been admitted and a removed one is out
	// for good (DESCRIPTION §7.1), so both get the answer an unknown token gets: the response says
	// nothing about which of the two it was. The token is real, though, so the refusal is marked benign:
	// the ban engine counts guesses, not a client that is still polling the link of a node the operator
	// disabled.
	if owner.State != store.StateActive && owner.State != store.StateUnavailable && owner.State != store.StateBlocked {
		markBenign(w)
		writeProblem(w, http.StatusNotFound, proto.NewProblem(http.StatusNotFound,
			"subscription_not_found", "Not Found", "no subscription for this token"))
		return
	}

	peers, err := h.peers(r, owner)
	if err != nil {
		h.opts.Logger.Error("subscription peers", "err", err)
		writeProblem(w, http.StatusInternalServerError, proto.NewProblem(http.StatusInternalServerError,
			proto.CodeInternal, "Internal Server Error", "the server could not build the peer list"))
		return
	}

	var (
		body []byte
		kind string
	)
	if jsonFormat {
		body, err = sub.RenderJSON(peers, sub.Options{
			SubscriptionURL: h.subscriptionURL(token),
			Fragment:        h.opts.Fragment,
			RecordFragment:  h.opts.RecordFragment,
		})
		kind = "application/json; charset=utf-8"
	} else {
		var list string
		list, err = sub.RenderList(peers, sub.Options{FragmentParam: h.opts.FragmentParam, Fragment: h.opts.Fragment, RecordFragment: h.opts.RecordFragment})
		body, kind = []byte(list), "text/plain; charset=utf-8"
	}
	if err != nil {
		h.opts.Logger.Error("subscription render", "err", err)
		writeProblem(w, http.StatusInternalServerError, proto.NewProblem(http.StatusInternalServerError,
			proto.CodeInternal, "Internal Server Error", "the server could not render the peer list"))
		return
	}

	etag := sub.ETag(body)
	w.Header().Set("ETag", etag)
	// A subscription is a capability, not public content: no shared cache may keep it.
	w.Header().Set("Cache-Control", "no-store")
	if match := r.Header.Get("If-None-Match"); match != "" && match == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", kind)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)

	h.opts.Logger.Debug("subscription served",
		"uv", owner.ID, "format", map[bool]string{true: "json", false: "list"}[jsonFormat], "peers", len(peers))
}

// peers is the peer list: every node a client may dial. A pending or blocked node is absent on
// purpose — the state machine's decision is what a subscription reflects.
//
// The owner's own node carries its self credential; every other node carries the pair credential
// this owner shares with it (DESCRIPTION §6.4), which is the credential the peer's inbound accepts and
// the only one this subscription is allowed to expose (§6.5). It is derived from the two ids and the
// owner's epoch, so rebuilding a peer changes its domain and path in the list but not the credential.
func (h *Handler) peers(r *http.Request, owner store.UV) ([]sub.Peer, error) {
	nodes, err := h.opts.Store.ListUVs(r.Context(), store.UVFilter{
		States: []store.State{store.StateActive, store.StateUnavailable},
	})
	if err != nil {
		return nil, err
	}
	// A node that reported a spent budget carries nothing for this subscription until its
	// period turns over; the link would answer nothing.
	limited, err := h.opts.Store.TrafficLimited(r.Context())
	if err != nil {
		h.opts.Logger.Warn("subscription: reading limited nodes", "err", err)
		limited = nil
	}
	out := make([]sub.Peer, 0, len(nodes))
	// What each node serves decides which links it gets. A node that never reported anything is read as
	// the TLS profile alone, which is what every node served before the report existed.
	transports, err := h.opts.Store.UVTransports(r.Context())
	if err != nil {
		h.opts.Logger.Warn("subscription: reading the reported transports", "err", err)
		transports = nil
	}
	// The renderings are read the same way: a failure leaves every node on the profile's default, which
	// is the link it certainly serves.
	renderings, err := h.opts.Store.UVRenderings(r.Context())
	if err != nil {
		h.opts.Logger.Warn("subscription: reading the reported renderings", "err", err)
		renderings = nil
	}
	for _, node := range nodes {
		if limited[node.ID] {
			continue
		}
		profile, err := profileOf(node)
		if err != nil {
			// A node whose record cannot be read must not poison the whole list.
			h.opts.Logger.Warn("skipping a node with an unreadable profile", "uv", node.ID, "err", err)
			continue
		}
		uuid := profile.UUID
		if node.ID != owner.ID {
			// Both ends of a pair derive from the lower epoch, so a node enrolled before or after a
			// rotation still agrees with a peer whose row has not caught up yet.
			epoch := owner.CredentialEpoch
			if node.CredentialEpoch < epoch {
				epoch = node.CredentialEpoch
			}
			if epoch < 1 {
				epoch = 1
			}
			uuid, err = cred.Pair(h.opts.MasterKey, owner.ID, node.ID, epoch)
			if err != nil {
				h.opts.Logger.Error("subscription: derive a pair credential", "uv", owner.ID, "peer", node.ID, "err", err)
				continue
			}
		}
		kinds := transports[node.ID]
		if len(kinds) == 0 {
			kinds = []string{proto.KindVLESS}
		}
		out = append(out, sub.Peer{
			ID:         node.ID,
			Label:      labelOf(node, profile),
			Domain:     node.Domain,
			UUID:       uuid,
			Path:       profile.Path,
			Degraded:   node.State == store.StateUnavailable,
			Transports: kinds,
			Renderings: renderings[node.ID],
		})
	}
	return out, nil
}

// profileOf decodes the profile stored at enrollment. The UUID in it is the node's self credential:
// the owner's own devices use it, and it is never handed out for another node (those get the pair
// credential in peers).
func profileOf(node store.UV) (proto.Profile, error) {
	var profile proto.Profile
	if err := json.Unmarshal([]byte(node.ProfileJSON), &profile); err != nil {
		return proto.Profile{}, err
	}
	if profile.Domain == "" || profile.UUID == "" || profile.Path == "" {
		return proto.Profile{}, errors.New("incomplete profile")
	}
	return profile, nil
}

func labelOf(node store.UV, profile proto.Profile) string {
	if node.Label != "" {
		return node.Label
	}
	if profile.Label != "" {
		return profile.Label
	}
	return node.Domain
}

// subscriptionURL is what a client can paste back to find the profile again.
func (h *Handler) subscriptionURL(token string) string {
	scheme := "https"
	if h.opts.Domain == "" {
		return ""
	}
	return scheme + "://" + h.opts.Domain + "/sub/" + token
}
