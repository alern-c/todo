package handler

import (
	"encoding/json"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/uptrace/bun"

	"todo/internal/model"
	"todo/internal/repository"
)

const (
	maxBodyBytes     = 8 << 10
	maxTitleRunes    = 255
	defaultListLimit = 20
	maxListLimit     = 100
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

type listTodosResponse struct {
	Todos      []model.Todo `json:"todos"`
	NextCursor *int64       `json:"next_cursor"`
}

func (h *Todos) List(w http.ResponseWriter, r *http.Request) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorBody("query string is malformed"))
		return
	}

	limit := int64(defaultListLimit)
	if query.Has("limit") {
		parsed, err := strconv.ParseInt(query.Get("limit"), 10, 64)
		if err != nil || parsed < 1 || parsed > maxListLimit {
			writeJSON(w, http.StatusBadRequest, errorBody("limit must be an integer between 1 and 100"))
			return
		}
		limit = parsed
	}

	var cursor int64
	if query.Has("cursor") {
		parsed, err := strconv.ParseInt(query.Get("cursor"), 10, 64)
		if err != nil || parsed < 1 {
			writeJSON(w, http.StatusBadRequest, errorBody("cursor must be a positive integer"))
			return
		}
		cursor = parsed
	}

	todos, next, err := repository.ListTodos(r.Context(), h.db, cursor, int(limit))
	if err != nil {
		log.Printf("list todos: %v", err)
		writeJSON(w, http.StatusInternalServerError, errorBody("failed to list todos"))
		return
	}

	writeJSON(w, http.StatusOK, listTodosResponse{Todos: todos, NextCursor: next})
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
