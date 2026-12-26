package demoapi

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync"

	"github.com/kydyrmyshev/iexpect-go/gen"
)

type Category struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type Client struct {
	ID       string `json:"id"`
	FullName string `json:"fullName"`
	Phone    string `json:"phone"`
	Card     string `json:"card"`
	Email    string `json:"email"`
}

type User struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
}

type Post struct {
	ID     string `json:"id"`
	UserID string `json:"userId"`
	Title  string `json:"title"`
	Status string `json:"status"`
}

type store struct {
	mu         sync.Mutex
	categories map[string]Category
	clients    map[string]Client
	users      map[string]User
	posts      map[string]Post
}

var phoneRe = regexp.MustCompile(`^\+996\d{9}$`)

func Handler() http.Handler {
	s := &store{categories: map[string]Category{}, clients: map[string]Client{}, users: map[string]User{}, posts: map[string]Post{}}
	mux := http.NewServeMux()

	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"status": "ok"})
	})

	mux.HandleFunc("GET /categories", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		list := make([]Category, 0, len(s.categories))
		for _, c := range s.categories {
			list = append(list, c)
		}
		writeJSON(w, 200, map[string]any{"data": list, "total": len(list)})
	})

	mux.HandleFunc("POST /categories", func(w http.ResponseWriter, r *http.Request) {
		var in Category
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || strings.TrimSpace(in.Name) == "" {
			writeJSON(w, 400, map[string]any{"error": "name is required"})
			return
		}
		in.ID = newID()
		s.mu.Lock()
		s.categories[in.ID] = in
		s.mu.Unlock()
		writeJSON(w, 201, map[string]any{"data": in})
	})

	mux.HandleFunc("GET /categories/{id}", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		c, ok := s.categories[r.PathValue("id")]
		s.mu.Unlock()
		if !ok {
			writeJSON(w, 404, map[string]any{"error": "not found"})
			return
		}
		writeJSON(w, 200, map[string]any{"data": c})
	})

	mux.HandleFunc("PUT /categories/{id}", func(w http.ResponseWriter, r *http.Request) {
		var in Category
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || strings.TrimSpace(in.Name) == "" {
			writeJSON(w, 400, map[string]any{"error": "name is required"})
			return
		}
		id := r.PathValue("id")
		s.mu.Lock()
		defer s.mu.Unlock()
		if _, ok := s.categories[id]; !ok {
			writeJSON(w, 404, map[string]any{"error": "not found"})
			return
		}
		in.ID = id
		s.categories[id] = in
		writeJSON(w, 200, map[string]any{"data": in})
	})

	mux.HandleFunc("DELETE /categories/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		s.mu.Lock()
		defer s.mu.Unlock()
		if _, ok := s.categories[id]; !ok {
			writeJSON(w, 404, map[string]any{"error": "not found"})
			return
		}
		delete(s.categories, id)
		w.WriteHeader(204)
	})

	mux.HandleFunc("POST /clients", func(w http.ResponseWriter, r *http.Request) {
		var in Client
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			writeJSON(w, 400, map[string]any{"error": "invalid json"})
			return
		}
		var errs []string
		if len(strings.Fields(in.FullName)) < 2 {
			errs = append(errs, "fullName: need at least first and last name")
		}
		if !phoneRe.MatchString(in.Phone) {
			errs = append(errs, "phone: expected +996XXXXXXXXX")
		}
		if !gen.LuhnValid(in.Card) {
			errs = append(errs, "card: invalid number")
		}
		if !strings.Contains(in.Email, "@") {
			errs = append(errs, "email: invalid")
		}
		if len(errs) > 0 {
			writeJSON(w, 422, map[string]any{"errors": errs})
			return
		}
		in.ID = newID()
		in.Card = "**** " + in.Card[len(in.Card)-4:]
		s.mu.Lock()
		s.clients[in.ID] = in
		s.mu.Unlock()
		writeJSON(w, 201, map[string]any{"data": in})
	})

	mux.HandleFunc("GET /clients/{id}", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		c, ok := s.clients[r.PathValue("id")]
		s.mu.Unlock()
		if !ok {
			writeJSON(w, 404, map[string]any{"error": "not found"})
			return
		}
		writeJSON(w, 200, map[string]any{"data": c})
	})

	mux.HandleFunc("POST /users", func(w http.ResponseWriter, r *http.Request) {
		var in User
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			writeJSON(w, 400, map[string]any{"error": "invalid json"})
			return
		}
		var errs []string
		if strings.TrimSpace(in.Name) == "" {
			errs = append(errs, "name: is required")
		}
		if !strings.Contains(in.Email, "@") {
			errs = append(errs, "email: invalid")
		}
		if len(errs) > 0 {
			writeJSON(w, 422, map[string]any{"errors": errs})
			return
		}
		in.ID = newID()
		s.mu.Lock()
		s.users[in.ID] = in
		s.mu.Unlock()
		writeJSON(w, 201, map[string]any{"data": in})
	})

	mux.HandleFunc("GET /users/{id}", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		u, ok := s.users[r.PathValue("id")]
		s.mu.Unlock()
		if !ok {
			writeJSON(w, 404, map[string]any{"error": "not found"})
			return
		}
		writeJSON(w, 200, map[string]any{"data": u})
	})

	mux.HandleFunc("DELETE /users/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		s.mu.Lock()
		defer s.mu.Unlock()
		if _, ok := s.users[id]; !ok {
			writeJSON(w, 404, map[string]any{"error": "not found"})
			return
		}
		delete(s.users, id)
		w.WriteHeader(204)
	})

	mux.HandleFunc("POST /posts", func(w http.ResponseWriter, r *http.Request) {
		var in Post
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			writeJSON(w, 400, map[string]any{"error": "invalid json"})
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if _, ok := s.users[in.UserID]; !ok {
			writeJSON(w, 404, map[string]any{"error": "user not found"})
			return
		}
		if strings.TrimSpace(in.Title) == "" {
			writeJSON(w, 422, map[string]any{"errors": []string{"title: is required"}})
			return
		}
		in.ID, in.Status = newID(), "draft"
		s.posts[in.ID] = in
		writeJSON(w, 201, map[string]any{"data": in})
	})

	mux.HandleFunc("GET /posts/{id}", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		p, ok := s.posts[r.PathValue("id")]
		s.mu.Unlock()
		if !ok {
			writeJSON(w, 404, map[string]any{"error": "not found"})
			return
		}
		writeJSON(w, 200, map[string]any{"data": p})
	})

	mux.HandleFunc("POST /posts/{id}/publish", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		p, ok := s.posts[r.PathValue("id")]
		if !ok {
			writeJSON(w, 404, map[string]any{"error": "not found"})
			return
		}
		if p.Status != "draft" {
			writeJSON(w, 409, map[string]any{"error": "already " + p.Status})
			return
		}
		p.Status = "published"
		s.posts[p.ID] = p
		writeJSON(w, 200, map[string]any{"data": p})
	})

	return mux
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func newID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("%x", b)
}
