package controller

import (
	"encoding/json"
	"net/http"

	"goProjectStructure/internal/handler/dto"
	"goProjectStructure/internal/handler/services"
	"goProjectStructure/internal/middleware"
	"goProjectStructure/internal/reuse"

	"github.com/go-chi/chi/v5"
)

type StudentTodoController struct {
	service services.StudentTodoService
}

func NewStudentTodoController(service services.StudentTodoService) *StudentTodoController {
	return &StudentTodoController{service: service}
}

func (c *StudentTodoController) GetBoardState(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized access")
		return
	}
	state, err := c.service.GetBoardState(r.Context(), claims.UserID)
	if err != nil {
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}
	reuse.Success(w, "To-Do board fetched", state)
}

func (c *StudentTodoController) CreateSubject(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized access")
		return
	}
	var req dto.CreateStudySubjectRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		reuse.Error(w, http.StatusBadRequest, "invalid request body")
		return
	}
	subj, err := c.service.CreateSubject(r.Context(), claims.UserID, req)
	if err != nil {
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}
	reuse.Success(w, "Subject created", subj)
}

func (c *StudentTodoController) DeleteSubject(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized access")
		return
	}
	id := chi.URLParam(r, "id")
	if err := c.service.DeleteSubject(r.Context(), id, claims.UserID); err != nil {
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}
	reuse.Success(w, "Subject deleted", nil)
}

func (c *StudentTodoController) CreateRoutineSlot(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized access")
		return
	}
	var req dto.CreateRoutineSlotRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		reuse.Error(w, http.StatusBadRequest, "invalid request body")
		return
	}
	slot, err := c.service.CreateRoutineSlot(r.Context(), claims.UserID, req)
	if err != nil {
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}
	reuse.Success(w, "Weekly routine slot added", slot)
}

func (c *StudentTodoController) DeleteRoutineSlot(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized access")
		return
	}
	id := chi.URLParam(r, "id")
	if err := c.service.DeleteRoutineSlot(r.Context(), id, claims.UserID); err != nil {
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}
	reuse.Success(w, "Weekly routine slot deleted", nil)
}

func (c *StudentTodoController) CreateTask(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized access")
		return
	}
	var req dto.CreateTodoTaskRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		reuse.Error(w, http.StatusBadRequest, "invalid request body")
		return
	}
	task, err := c.service.CreateTask(r.Context(), claims.UserID, req)
	if err != nil {
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}
	reuse.Success(w, "Task created", task)
}

func (c *StudentTodoController) UpdateTask(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized access")
		return
	}
	id := chi.URLParam(r, "id")
	var req dto.UpdateTodoTaskRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		reuse.Error(w, http.StatusBadRequest, "invalid request body")
		return
	}
	task, err := c.service.UpdateTask(r.Context(), id, claims.UserID, req)
	if err != nil {
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}
	reuse.Success(w, "Task updated", task)
}

func (c *StudentTodoController) DeleteTask(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized access")
		return
	}
	id := chi.URLParam(r, "id")
	if err := c.service.DeleteTask(r.Context(), id, claims.UserID); err != nil {
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}
	reuse.Success(w, "Task deleted", nil)
}

func (c *StudentTodoController) MoveBacklogToToday(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized access")
		return
	}
	moved, err := c.service.MoveBacklogToToday(r.Context(), claims.UserID)
	if err != nil {
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}
	reuse.Success(w, "Backlog moved to today", map[string]int{"moved": moved})
}
