package web

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"

	"db-mcp-hub/internal/config"
)

const (
	tokenPlaceholder = "<YOUR_MCP_TOKEN>"
	legacyTokenID    = "legacy"
	legacyTokenName  = "旧版令牌"
)

var errTokenNotFound = errors.New("令牌不存在")

type tokenView struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Token      string   `json:"token,omitempty"`
	SourceIDs  []string `json:"sourceIds"`
	AllSources bool     `json:"allSources"`
	Legacy     bool     `json:"legacy"`
}

func serverHasAnyToken(srv config.ServerConfig) bool {
	return srv.AuthToken != "" || len(srv.Tokens) > 0
}

func anonymousAllowed(srv config.ServerConfig) bool {
	return !serverHasAnyToken(srv) && !srv.DenyAnonymous
}

func serverAuthRequired(srv config.ServerConfig) bool {
	return serverHasAnyToken(srv) || srv.DenyAnonymous
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func randomToken(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func randomHex(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func normalizeTokenFields(name string, sourceIDs []string, allSources bool, existingName string) (string, []string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = existingName
	}
	if name == "" {
		name = "MCP Token"
	}
	if len([]byte(name)) > 120 {
		return "", nil, errors.New("令牌名称过长")
	}
	if allSources {
		return name, nil, nil
	}
	seen := make(map[string]struct{}, len(sourceIDs))
	out := make([]string, 0, len(sourceIDs))
	for _, raw := range sourceIDs {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return name, out, nil
}

func (h *Handler) validateTokenSourceIDs(sourceIDs []string) error {
	if len(sourceIDs) == 0 {
		return nil
	}
	cfg := h.Store.GetConfig()
	valid := make(map[string]struct{}, len(cfg.Sources))
	for _, src := range cfg.Sources {
		valid[src.ID] = struct{}{}
	}
	for _, id := range sourceIDs {
		if _, ok := valid[id]; !ok {
			return errors.New("数据源不存在: " + id)
		}
	}
	return nil
}

func (h *Handler) handleListTokens(w http.ResponseWriter, r *http.Request) {
	cfg := h.Store.GetConfig()
	tokens := make([]tokenView, 0, len(cfg.Server.Tokens)+1)

	hasLegacyTokenEntry := false
	for _, t := range cfg.Server.Tokens {
		if t.ID == legacyTokenID {
			hasLegacyTokenEntry = true
			break
		}
	}
	if cfg.Server.AuthToken != "" && !hasLegacyTokenEntry {
		tokens = append(tokens, tokenView{
			ID:         legacyTokenID,
			Name:       legacyTokenName,
			Token:      cfg.Server.AuthToken,
			SourceIDs:  []string{},
			AllSources: true,
			Legacy:     true,
		})
	}

	for _, t := range cfg.Server.Tokens {
		ids := make([]string, len(t.SourceIDs))
		copy(ids, t.SourceIDs)
		name := t.Name
		if name == "" {
			name = "MCP Token"
		}
		tokens = append(tokens, tokenView{
			ID:         t.ID,
			Name:       name,
			Token:      t.Token,
			SourceIDs:  ids,
			AllSources: t.AllSources,
			Legacy:     t.ID == legacyTokenID,
		})
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"tokens":    tokens,
		"anonymous": anonymousAllowed(cfg.Server),
	})
}

func (h *Handler) handleCreateToken(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name       string   `json:"name"`
		SourceIDs  []string `json:"sourceIds"`
		AllSources bool     `json:"allSources"`
	}
	if err := decodeJSONBody(w, r, 64<<10, &req); err != nil {
		writeDecodeError(w, err)
		return
	}
	name, sourceIDs, err := normalizeTokenFields(req.Name, req.SourceIDs, req.AllSources, "")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := h.validateTokenSourceIDs(sourceIDs); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	plain, err := randomToken(32)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "生成令牌失败")
		return
	}
	rawID, err := randomHex(12)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "生成令牌失败")
		return
	}
	id := "tok_" + rawID
	hash := sha256Hex(plain)

	err = h.Store.ModifyServer(func(s *config.ServerConfig) error {
		for _, t := range s.Tokens {
			if t.ID == id {
				return errors.New("令牌 ID 冲突，请重试")
			}
		}
		s.Tokens = append(s.Tokens, config.AccessToken{
			ID:         id,
			Name:       name,
			Hash:       hash,
			Token:      plain,
			SourceIDs:  sourceIDs,
			AllSources: req.AllSources,
		})
		s.DenyAnonymous = true
		return nil
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"id":    id,
		"token": plain,
	})
}

func (h *Handler) handleUpdateToken(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		writeError(w, http.StatusNotFound, "令牌不存在")
		return
	}

	var req struct {
		Name       string   `json:"name"`
		SourceIDs  []string `json:"sourceIds"`
		AllSources bool     `json:"allSources"`
	}
	if err := decodeJSONBody(w, r, 64<<10, &req); err != nil {
		writeDecodeError(w, err)
		return
	}

	cfg := h.Store.GetConfig()
	existingName := ""
	found := false
	if id == legacyTokenID && cfg.Server.AuthToken != "" {
		existingName = legacyTokenName
		found = true
	}
	if !found {
		for _, t := range cfg.Server.Tokens {
			if t.ID == id {
				existingName = t.Name
				found = true
				break
			}
		}
	}
	if !found {
		writeError(w, http.StatusNotFound, "令牌不存在")
		return
	}

	name, sourceIDs, err := normalizeTokenFields(req.Name, req.SourceIDs, req.AllSources, existingName)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := h.validateTokenSourceIDs(sourceIDs); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	err = h.Store.ModifyServer(func(s *config.ServerConfig) error {
		if id == legacyTokenID && s.AuthToken != "" {
			legacyPlain := s.AuthToken
			legacyHash := sha256Hex(legacyPlain)
			s.AuthToken = ""
			entry := config.AccessToken{
				ID:         legacyTokenID,
				Name:       name,
				Hash:       legacyHash,
				Token:      legacyPlain,
				SourceIDs:  sourceIDs,
				AllSources: req.AllSources,
			}
			replaced := false
			for i := range s.Tokens {
				if s.Tokens[i].ID == legacyTokenID {
					s.Tokens[i] = entry
					replaced = true
					break
				}
			}
			if !replaced {
				s.Tokens = append(s.Tokens, entry)
			}
			s.DenyAnonymous = true
			return nil
		}

		for i := range s.Tokens {
			if s.Tokens[i].ID == id {
				s.Tokens[i].Name = name
				s.Tokens[i].SourceIDs = sourceIDs
				s.Tokens[i].AllSources = req.AllSources
				return nil
			}
		}
		return errTokenNotFound
	})
	if err != nil {
		if errors.Is(err, errTokenNotFound) {
			writeError(w, http.StatusNotFound, "令牌不存在")
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"id":      id,
		"updated": true,
	})
}

func (h *Handler) handleDeleteToken(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		writeError(w, http.StatusNotFound, "令牌不存在")
		return
	}

	err := h.Store.ModifyServer(func(s *config.ServerConfig) error {
		removed := false
		if id == legacyTokenID && s.AuthToken != "" {
			s.AuthToken = ""
			removed = true
		}
		kept := make([]config.AccessToken, 0, len(s.Tokens))
		for _, t := range s.Tokens {
			if t.ID == id {
				removed = true
				continue
			}
			kept = append(kept, t)
		}
		s.Tokens = kept
		if !removed {
			return errTokenNotFound
		}
		s.DenyAnonymous = true
		return nil
	})
	if err != nil {
		if errors.Is(err, errTokenNotFound) {
			writeError(w, http.StatusNotFound, "令牌不存在")
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

func (h *Handler) handleUpdateTokenAccess(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Anonymous bool `json:"anonymous"`
	}
	if err := decodeJSONBody(w, r, 4096, &req); err != nil {
		writeDecodeError(w, err)
		return
	}

	err := h.Store.ModifyServer(func(s *config.ServerConfig) error {
		if req.Anonymous {
			if serverHasAnyToken(*s) {
				return errors.New("存在令牌时不能开启匿名访问")
			}
			s.DenyAnonymous = false
			return nil
		}
		s.DenyAnonymous = true
		return nil
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	cfg := h.Store.GetConfig()
	writeJSON(w, http.StatusOK, map[string]any{
		"anonymous": anonymousAllowed(cfg.Server),
	})
}
