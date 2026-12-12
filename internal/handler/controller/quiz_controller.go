package controller

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"goProjectStructure/internal/handler/dto"
	"goProjectStructure/internal/handler/services"
	"goProjectStructure/internal/middleware"
	"goProjectStructure/internal/reuse"

	"github.com/go-chi/chi/v5"
)

type QuizController struct {
	quizService services.QuizService
}

func NewQuizController(quizService services.QuizService) *QuizController {
	return &QuizController{quizService: quizService}
}

// GenerateQuiz generates an adaptive quiz focused on student's weak areas
func (c *QuizController) GenerateQuiz(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	userID := "guest-user"
	if claims != nil && claims.UserID != "" {
		userID = claims.UserID
	}

	var req dto.GenerateQuizRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		reuse.Error(w, http.StatusBadRequest, "invalid request body")
		return
	}

	if err := reuse.ValidateStruct(req); err != nil {
		reuse.Error(w, http.StatusUnprocessableEntity, err.Error())
		return
	}

	if req.APIKey == "" {
		if headerKey := r.Header.Get("X-Gemini-API-Key"); headerKey != "" {
			req.APIKey = headerKey
		} else if headerKey := r.Header.Get("X-Google-API-Key"); headerKey != "" {
			req.APIKey = headerKey
		} else if headerKey := r.Header.Get("X-OpenAI-API-Key"); headerKey != "" {
			req.APIKey = headerKey
		} else if headerKey := r.Header.Get("X-API-Key"); headerKey != "" {
			req.APIKey = headerKey
		}
	}

	quiz, err := c.quizService.GenerateQuiz(r.Context(), userID, req)
	if err != nil {
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	reuse.Success(w, "adaptive quiz generated successfully", quiz)
}

// GenerateQuizStream streams live batch progress events via SSE and emits the full quiz on completion.
func (c *QuizController) GenerateQuizStream(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	userID := "guest-user"
	if claims != nil && claims.UserID != "" {
		userID = claims.UserID
	}

	var req dto.GenerateQuizRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		reuse.Error(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if err := reuse.ValidateStruct(req); err != nil {
		reuse.Error(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	if req.APIKey == "" {
		if headerKey := r.Header.Get("X-Gemini-API-Key"); headerKey != "" {
			req.APIKey = headerKey
		} else if headerKey := r.Header.Get("X-Google-API-Key"); headerKey != "" {
			req.APIKey = headerKey
		} else if headerKey := r.Header.Get("X-OpenAI-API-Key"); headerKey != "" {
			req.APIKey = headerKey
		} else if headerKey := r.Header.Get("X-API-Key"); headerKey != "" {
			req.APIKey = headerKey
		}
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		reuse.Error(w, http.StatusInternalServerError, "streaming is not supported by this server")
		return
	}

	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("Content-Encoding", "identity")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	_, _ = fmt.Fprint(w, ": connected\n\n")
	flusher.Flush()

	var writeMu sync.Mutex
	rc := http.NewResponseController(w)
	writeEvent := func(payload map[string]any) {
		b, err := json.Marshal(payload)
		if err != nil {
			return
		}
		writeMu.Lock()
		defer writeMu.Unlock()
		_ = rc.SetWriteDeadline(time.Now().Add(60 * time.Second))
		_, _ = fmt.Fprintf(w, "data: %s\n\n", b)
		flusher.Flush()
	}

	heartbeatDone := make(chan struct{})
	defer close(heartbeatDone)
	go func() {
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-r.Context().Done():
				return
			case <-heartbeatDone:
				return
			case <-ticker.C:
				writeMu.Lock()
				_ = rc.SetWriteDeadline(time.Now().Add(60 * time.Second))
				_, _ = fmt.Fprint(w, ": keep-alive\n\n")
				flusher.Flush()
				writeMu.Unlock()
			}
		}
	}()

	quiz, err := c.quizService.GenerateQuizStream(r.Context(), userID, req, func(ev services.QuizProgressEvent) {
		writeEvent(map[string]any{
			"type":              "progress",
			"stage":             ev.Stage,
			"message":           ev.Message,
			"completed_batches": ev.CompletedBatches,
			"total_batches":     ev.TotalBatches,
			"questions_ready":   ev.QuestionsReady,
			"target_questions":  ev.TargetQuestions,
		})
	})
	if err != nil {
		writeEvent(map[string]any{
			"type":    "error",
			"message": err.Error(),
		})
		return
	}

	writeEvent(map[string]any{
		"type": "done",
		"quiz": quiz,
	})
}

// GetQuiz retrieves a quiz with its questions
func (c *QuizController) GetQuiz(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	userID := "guest-user"
	if claims != nil && claims.UserID != "" {
		userID = claims.UserID
	}

	quizID := chi.URLParam(r, "id")
	quiz, err := c.quizService.GetQuiz(r.Context(), quizID, userID)
	if err != nil {
		reuse.Error(w, http.StatusNotFound, err.Error())
		return
	}

	reuse.Success(w, "quiz retrieved successfully", quiz)
}

// ListQuizzes lists all quizzes generated for the student
func (c *QuizController) ListQuizzes(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	userID := "guest-user"
	if claims != nil && claims.UserID != "" {
		userID = claims.UserID
	}

	quizzes, err := c.quizService.ListQuizzes(r.Context(), userID)
	if err != nil {
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	reuse.Success(w, "quizzes retrieved successfully", quizzes)
}

// DeleteQuiz deletes a quiz by ID
func (c *QuizController) DeleteQuiz(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	userID := "guest-user"
	if claims != nil && claims.UserID != "" {
		userID = claims.UserID
	}

	quizID := chi.URLParam(r, "id")
	if err := c.quizService.DeleteQuiz(r.Context(), quizID, userID); err != nil {
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	reuse.Success(w, "quiz deleted successfully", map[string]string{"id": quizID})
}

// ListAttempts retrieves past attempts for a quiz or for all quizzes by student
func (c *QuizController) ListAttempts(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	userID := "guest-user"
	if claims != nil && claims.UserID != "" {
		userID = claims.UserID
	}

	quizID := chi.URLParam(r, "id")
	if quizID == "" {
		quizID = r.URL.Query().Get("quiz_id")
	}

	attempts, err := c.quizService.ListAttempts(r.Context(), userID, quizID)
	if err != nil {
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	reuse.Success(w, "quiz attempts retrieved successfully", attempts)
}

// SubmitQuiz evaluates answers and automatically updates the student's cognitive memory profile
func (c *QuizController) SubmitQuiz(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	userID := "guest-user"
	if claims != nil && claims.UserID != "" {
		userID = claims.UserID
	}

	quizID := chi.URLParam(r, "id")
	var req dto.SubmitQuizRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		reuse.Error(w, http.StatusBadRequest, "invalid request body")
		return
	}

	if err := reuse.ValidateStruct(req); err != nil {
		reuse.Error(w, http.StatusUnprocessableEntity, err.Error())
		return
	}

	result, err := c.quizService.SubmitQuiz(r.Context(), quizID, userID, req)
	if err != nil {
		var persistenceErr *services.QuizAttemptPersistenceError
		if errors.As(err, &persistenceErr) {
			reuse.Error(w, http.StatusInternalServerError, err.Error())
			return
		}
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	reuse.Success(w, "quiz submitted and cognitive profile updated", result)
}

// GetCognitiveProfile returns the student's memory profile (weak topics, exam traps, streak)
func (c *QuizController) GetCognitiveProfile(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	userID := "guest-user"
	if claims != nil && claims.UserID != "" {
		userID = claims.UserID
	}

	profile, err := c.quizService.GetCognitiveProfile(r.Context(), userID)
	if err != nil {
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	reuse.Success(w, "cognitive profile retrieved successfully", profile)
}

// UpdateCognitiveProfile updates student goals (target exam, academic level)
func (c *QuizController) UpdateCognitiveProfile(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized access")
		return
	}

	var req dto.UpdateCognitiveProfileRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		reuse.Error(w, http.StatusBadRequest, "invalid request body")
		return
	}

	if err := reuse.ValidateStruct(req); err != nil {
		reuse.Error(w, http.StatusUnprocessableEntity, err.Error())
		return
	}

	profile, err := c.quizService.UpdateCognitiveProfile(r.Context(), claims.UserID, req)
	if err != nil {
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}

	reuse.Success(w, "cognitive profile updated successfully", profile)
}
