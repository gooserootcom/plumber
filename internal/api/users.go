package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"goosecicd/internal/auth"
	"goosecicd/internal/store"
)

const sessionTTL = 14 * 24 * time.Hour

func (s *Server) setupStatus(w http.ResponseWriter, r *http.Request) {
	n, err := s.S.CountUsers(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"needs_setup": n == 0, "version": s.Version})
}

// setup creates the first admin account.
func (s *Server) setup(w http.ResponseWriter, r *http.Request) {
	n, _ := s.S.CountUsers(r.Context())
	if n > 0 {
		httpError(w, http.StatusConflict, "already set up")
		return
	}
	var in struct{ Username, Password, DisplayName, Email string }
	if err := decode(r, &in); err != nil {
		s.fail(w, err)
		return
	}
	if err := validCreds(in.Username, in.Password); err != "" {
		httpError(w, 400, err)
		return
	}
	hash, _ := auth.HashPassword(in.Password)
	u := &store.User{Username: in.Username, DisplayName: in.DisplayName, Email: in.Email, PasswordHash: hash, Role: store.RoleAdmin}
	if err := s.S.CreateUser(r.Context(), u); err != nil {
		s.fail(w, err)
		return
	}
	s.S.Audit(r.Context(), u.Username, "setup", "", "created first admin")
	s.startSession(w, r, u)
	writeJSON(w, 201, u)
}

func validCreds(user, pass string) string {
	if len(user) < 2 || strings.ContainsAny(user, " /:@") {
		return "username must be at least 2 characters without spaces, '/', ':' or '@'"
	}
	if len(pass) < 8 {
		return "password must be at least 8 characters"
	}
	return ""
}

func (s *Server) startSession(w http.ResponseWriter, r *http.Request, u *store.User) {
	tok := auth.NewToken("gcs_")
	_ = s.S.CreateSession(r.Context(), auth.HashToken(tok), u.ID, time.Now().Add(sessionTTL))
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: tok, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode,
		Secure: r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https", MaxAge: int(sessionTTL.Seconds())})
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var in struct{ Username, Password string }
	if err := decode(r, &in); err != nil {
		s.fail(w, err)
		return
	}
	u, err := s.S.UserByName(r.Context(), in.Username)
	if err != nil || u.Disabled || !auth.CheckPassword(u.PasswordHash, in.Password) {
		time.Sleep(400 * time.Millisecond)
		httpError(w, http.StatusUnauthorized, "invalid username or password")
		return
	}
	s.startSession(w, r, u)
	s.S.Audit(r.Context(), u.Username, "login", "", r.RemoteAddr)
	writeJSON(w, 200, u)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		_ = s.S.DeleteSession(r.Context(), auth.HashToken(c.Value))
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, user(r)) }

// appearanceKey stores each user's UI preferences in the settings table. The admin
// settings API only exposes an allowlist of keys, so these never leak through it.
func appearanceKey(id int64) string { return fmt.Sprintf("user.%d.appearance", id) }

// getAppearance returns the caller's saved appearance preferences ({} if none).
// The schema is owned by the web UI; the server stores it as an opaque object.
func (s *Server) getAppearance(w http.ResponseWriter, r *http.Request) {
	v := s.S.Setting(r.Context(), appearanceKey(user(r).ID))
	if v == "" {
		v = "{}"
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = io.WriteString(w, v)
}

func (s *Server) putAppearance(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 8<<10+1))
	if err != nil {
		s.fail(w, err)
		return
	}
	if len(body) > 8<<10 {
		httpError(w, 413, "appearance preferences are too large")
		return
	}
	var obj map[string]any
	if err := json.Unmarshal(body, &obj); err != nil || obj == nil {
		httpError(w, 400, "appearance must be a JSON object")
		return
	}
	clean, _ := json.Marshal(obj)
	if err := s.S.SetSetting(r.Context(), appearanceKey(user(r).ID), string(clean)); err != nil {
		s.fail(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(clean)
}

func (s *Server) updateMe(w http.ResponseWriter, r *http.Request) {
	var in struct {
		DisplayName     string `json:"display_name"`
		Email           string `json:"email"`
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if err := decode(r, &in); err != nil {
		s.fail(w, err)
		return
	}
	u := *user(r)
	u.DisplayName, u.Email, u.PasswordHash = in.DisplayName, in.Email, ""
	if in.NewPassword != "" {
		full, _ := s.S.UserByID(r.Context(), u.ID)
		if !auth.CheckPassword(full.PasswordHash, in.CurrentPassword) {
			httpError(w, 400, "current password is incorrect")
			return
		}
		if len(in.NewPassword) < 8 {
			httpError(w, 400, "password must be at least 8 characters")
			return
		}
		u.PasswordHash, _ = auth.HashPassword(in.NewPassword)
	}
	if err := s.S.UpdateUser(r.Context(), &u); err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, 200, u)
}

func (s *Server) listTokens(w http.ResponseWriter, r *http.Request) {
	t, err := s.S.ListAPITokens(r.Context(), user(r).ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, 200, nonNil(t))
}

func (s *Server) createToken(w http.ResponseWriter, r *http.Request) {
	var in struct{ Name string }
	if err := decode(r, &in); err != nil || strings.TrimSpace(in.Name) == "" {
		httpError(w, 400, "name is required")
		return
	}
	tok := auth.NewToken("gct_")
	t, err := s.S.CreateAPIToken(r.Context(), user(r).ID, in.Name, auth.HashToken(tok))
	if err != nil {
		s.fail(w, err)
		return
	}
	s.S.Audit(r.Context(), user(r).Username, "token.create", in.Name, "")
	writeJSON(w, 201, map[string]any{"token": tok, "info": t})
}

func (s *Server) deleteToken(w http.ResponseWriter, r *http.Request) {
	if err := s.S.DeleteAPIToken(r.Context(), user(r).ID, idParam(r, "id")); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(204)
}

func (s *Server) listUsers(w http.ResponseWriter, r *http.Request) {
	us, err := s.S.ListUsers(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, 200, nonNil(us))
}

func validRole(r string) bool { return store.RoleRank(r) > 0 }

func (s *Server) createUser(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Username    string `json:"username"`
		Password    string `json:"password"`
		DisplayName string `json:"display_name"`
		Email       string `json:"email"`
		Role        string `json:"role"`
	}
	if err := decode(r, &in); err != nil {
		s.fail(w, err)
		return
	}
	if msg := validCreds(in.Username, in.Password); msg != "" {
		httpError(w, 400, msg)
		return
	}
	if !validRole(in.Role) {
		httpError(w, 400, "role must be viewer, developer, maintainer or admin")
		return
	}
	hash, _ := auth.HashPassword(in.Password)
	u := &store.User{Username: in.Username, DisplayName: in.DisplayName, Email: in.Email, PasswordHash: hash, Role: in.Role}
	if err := s.S.CreateUser(r.Context(), u); err != nil {
		s.fail(w, err)
		return
	}
	s.S.Audit(r.Context(), user(r).Username, "user.create", u.Username, u.Role)
	writeJSON(w, 201, u)
}

func (s *Server) updateUser(w http.ResponseWriter, r *http.Request) {
	u, err := s.S.UserByID(r.Context(), idParam(r, "id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	var in struct {
		DisplayName *string `json:"display_name"`
		Email       *string `json:"email"`
		Role        *string `json:"role"`
		Disabled    *bool   `json:"disabled"`
		Password    string  `json:"password"`
	}
	if err := decode(r, &in); err != nil {
		s.fail(w, err)
		return
	}
	if in.DisplayName != nil {
		u.DisplayName = *in.DisplayName
	}
	if in.Email != nil {
		u.Email = *in.Email
	}
	if in.Role != nil {
		if !validRole(*in.Role) {
			httpError(w, 400, "invalid role")
			return
		}
		if u.ID == user(r).ID && *in.Role != store.RoleAdmin {
			httpError(w, 400, "you cannot demote yourself")
			return
		}
		u.Role = *in.Role
	}
	if in.Disabled != nil {
		if u.ID == user(r).ID && *in.Disabled {
			httpError(w, 400, "you cannot disable yourself")
			return
		}
		u.Disabled = *in.Disabled
	}
	u.PasswordHash = ""
	if in.Password != "" {
		if len(in.Password) < 8 {
			httpError(w, 400, "password must be at least 8 characters")
			return
		}
		u.PasswordHash, _ = auth.HashPassword(in.Password)
	}
	if err := s.S.UpdateUser(r.Context(), u); err != nil {
		s.fail(w, err)
		return
	}
	s.S.Audit(r.Context(), user(r).Username, "user.update", u.Username, u.Role)
	writeJSON(w, 200, u)
}

func (s *Server) deleteUser(w http.ResponseWriter, r *http.Request) {
	id := idParam(r, "id")
	if id == user(r).ID {
		httpError(w, 400, "you cannot delete yourself")
		return
	}
	u, err := s.S.UserByID(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	if err := s.S.DeleteUser(r.Context(), id); err != nil {
		s.fail(w, err)
		return
	}
	_ = s.S.DeleteSetting(r.Context(), appearanceKey(id))
	s.S.Audit(r.Context(), user(r).Username, "user.delete", u.Username, "")
	w.WriteHeader(204)
}

// nonNil keeps JSON arrays from serialising as null.
func nonNil[T any](v []T) []T {
	if v == nil {
		return []T{}
	}
	return v
}
