package handler

import (
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/uptrace/bun"

	"todo/internal/model"
	"todo/internal/repository"
)

const (
	maxBodyBytes  = 8 << 10
	maxTitleRunes = 255
)

type Todos struct {
	db bun.IDB
}

func New(db bun.IDB) *Todos {
	return &Todos{db: db}
}

type createTodoRequest struct {
	Title *string `json:"title"`
}

func (h *Todos) Create(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()

	var req createTodoRequest
	if err := dec.Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, errorBody(err.Error()))
		return
	}
	if req.Title == nil {
		writeJSON(w, http.StatusBadRequest, errorBody("title is required"))
		return
	}
	if strings.ContainsRune(*req.Title, 0) {
		writeJSON(w, http.StatusBadRequest, errorBody("title must not contain a NUL character"))
		return
	}

	title := strings.TrimSpace(*req.Title)
	if title == "" {
		writeJSON(w, http.StatusBadRequest, errorBody("title must not be blank"))
		return
	}
	if utf8.RuneCountInString(title) > maxTitleRunes {
		writeJSON(w, http.StatusBadRequest, errorBody("title must be at most 255 characters"))
		return
	}

	todo := &model.Todo{Title: title}
	if err := repository.CreateTodo(r.Context(), h.db, todo); err != nil {
		log.Printf("create todo: %v", err)
		writeJSON(w, http.StatusInternalServerError, errorBody("failed to create todo"))
		return
	}

	writeJSON(w, http.StatusCreated, todo)
}

func errorBody(message string) map[string]string {
	return map[string]string{"error": message}
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		log.Printf("write response: %v", err)
	}
}
