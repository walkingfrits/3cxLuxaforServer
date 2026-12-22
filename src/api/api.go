package api

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"

	"github.com/frits/3cxluxafor/services"
)

// Lamp applies a color to a lamp (implemented by services.LampClient).
type Lamp interface {
	Apply(ctx context.Context, url, key string, col services.Color) error
}

type Server struct {
	Store      services.Store
	Lamp       Lamp
	AdminToken string
}

func (s *Server) Routes(frontendDir string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /webhook/status", s.webhookStatus)

	mux.HandleFunc("GET /api/users", s.admin(s.listUsers))
	mux.HandleFunc("POST /api/users", s.admin(s.createUser))
	mux.HandleFunc("PUT /api/users/{id}", s.admin(s.updateUser))
	mux.HandleFunc("DELETE /api/users/{id}", s.admin(s.deleteUser))
	mux.HandleFunc("GET /api/keys", s.admin(s.listKeys))
	mux.HandleFunc("POST /api/keys", s.admin(s.createKey))
	mux.HandleFunc("DELETE /api/keys/{id}", s.admin(s.deleteKey))

	mux.Handle("/", http.FileServer(http.Dir(frontendDir)))
	return mux
}

func (s *Server) admin(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if s.AdminToken == "" || subtle.ConstantTimeCompare([]byte(tok), []byte(s.AdminToken)) != 1 {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		h(w, r)
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, err error) {
	if errors.Is(err, services.ErrNotFound) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	log.Printf("error: %v", err)
	http.Error(w, "internal error", http.StatusInternalServerError)
}

type statusRequest struct {
	Extension string `json:"extension"`
	Status    string `json:"status"`
}

func (s *Server) webhookStatus(w http.ResponseWriter, r *http.Request) {
	key := r.Header.Get("X-API-Key")
	ok := false
	if key != "" {
		var err error
		if ok, err = s.Store.KeyExists(r.Context(), services.HashKey(key)); err != nil {
			fail(w, err)
			return
		}
	}
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	var req statusRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	status, valid := services.NormalizeStatus(req.Status)
	if !valid || req.Extension == "" {
		http.Error(w, "unknown status or missing extension", http.StatusBadRequest)
		return
	}
	u, err := s.Store.UserByExtension(r.Context(), req.Extension)
	if err != nil {
		fail(w, err)
		return
	}
	if err := s.Store.SetStatus(r.Context(), u.ID, status); err != nil {
		fail(w, err)
		return
	}
	if err := s.Lamp.Apply(r.Context(), u.LampURL, u.LampKey, services.ColorFor(status)); err != nil {
		log.Printf("lamp %s: %v", u.Extension, err)
		http.Error(w, "lamp unreachable", http.StatusBadGateway)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": status})
}

func (s *Server) listUsers(w http.ResponseWriter, r *http.Request) {
	us, err := s.Store.ListUsers(r.Context())
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, us)
}

func decodeUser(w http.ResponseWriter, r *http.Request, needKey bool) (services.User, bool) {
	var u services.User
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&u); err != nil {
		http.Error(w, "ongeldige JSON", http.StatusBadRequest)
		return u, false
	}
	var msg string
	switch {
	case u.Name == "":
		msg = "name is verplicht"
	case u.Extension == "":
		msg = "extension is verplicht"
	case u.LampURL == "":
		msg = "lamp_url is verplicht"
	case !strings.HasPrefix(u.LampURL, "http://") && !strings.HasPrefix(u.LampURL, "https://"):
		msg = "lamp_url moet beginnen met http:// of https://"
	case needKey && u.LampKey == "":
		msg = "lamp_key is verplicht"
	}
	if msg != "" {
		http.Error(w, msg, http.StatusBadRequest)
		return u, false
	}
	return u, true
}

func (s *Server) createUser(w http.ResponseWriter, r *http.Request) {
	u, ok := decodeUser(w, r, true)
	if !ok {
		return
	}
	u, err := s.Store.CreateUser(r.Context(), u)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, u)
}

func (s *Server) updateUser(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		http.Error(w, "bad id", http.StatusBadRequest)
		return
	}
	u, ok := decodeUser(w, r, false)
	if !ok {
		return
	}
	u.ID = id
	if err := s.Store.UpdateUser(r.Context(), u); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) deleteUser(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		http.Error(w, "bad id", http.StatusBadRequest)
		return
	}
	if err := s.Store.DeleteUser(r.Context(), id); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) listKeys(w http.ResponseWriter, r *http.Request) {
	ks, err := s.Store.ListKeys(r.Context())
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ks)
}

func (s *Server) createKey(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Label string `json:"label"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&req); err != nil || req.Label == "" {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	key, err := services.GenerateKey()
	if err != nil {
		fail(w, err)
		return
	}
	k, err := s.Store.CreateKey(r.Context(), req.Label, services.HashKey(key))
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"id": k.ID, "label": k.Label, "key": key})
}

func (s *Server) deleteKey(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		http.Error(w, "bad id", http.StatusBadRequest)
		return
	}
	if err := s.Store.DeleteKey(r.Context(), id); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
