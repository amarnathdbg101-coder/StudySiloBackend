package controller

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"goProjectStructure/internal/handler/dto"
	"goProjectStructure/internal/handler/services"
	"goProjectStructure/internal/middleware"
	"goProjectStructure/internal/reuse"

	"github.com/go-chi/chi/v5"
)

// StudyPlannerEngineController handles PDF syllabus audit, Q&A preferences, and personalized timetable endpoints.
type StudyPlannerEngineController struct {
	service services.StudyPlannerEngineService
}

// NewStudyPlannerEngineController constructs a StudyPlannerEngineController.
func NewStudyPlannerEngineController(service services.StudyPlannerEngineService) *StudyPlannerEngineController {
	return &StudyPlannerEngineController{service: service}
}

func (c *StudyPlannerEngineController) UploadSyllabus(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized access")
		return
	}

	var examName, rawText, filename, examDateStr string
	var pdfBytes []byte

	ct := r.Header.Get("Content-Type")
	if strings.Contains(ct, "multipart/form-data") {
		if err := r.ParseMultipartForm(16 << 20); err != nil {
			reuse.Error(w, http.StatusBadRequest, "failed to parse multipart upload (max 15MB)")
			return
		}
		examName = r.FormValue("exam_name")
		examDateStr = r.FormValue("exam_date")
		rawText = r.FormValue("raw_text")

		file, header, err := r.FormFile("file")
		if err == nil && file != nil {
			defer file.Close()
			filename = header.Filename
			if header.Size > 15<<20 {
				reuse.Error(w, http.StatusRequestEntityTooLarge, "PDF file exceeds 15MB limit")
				return
			}
			pdfBytes, err = io.ReadAll(io.LimitReader(file, 15<<20+1))
			if err != nil {
				reuse.Error(w, http.StatusBadRequest, "failed to read uploaded file")
				return
			}
		}
	} else {
		var body struct {
			ExamName string `json:"exam_name"`
			ExamDate string `json:"exam_date"`
			RawText  string `json:"raw_text"`
			Filename string `json:"filename"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			reuse.Error(w, http.StatusBadRequest, "invalid request body")
			return
		}
		examName = body.ExamName
		examDateStr = body.ExamDate
		rawText = body.RawText
		filename = body.Filename
		if filename == "" {
			filename = "pasted-syllabus.txt"
		}
	}

	var examDate *time.Time
	if strings.TrimSpace(examDateStr) != "" {
		if parsed, err := time.Parse("2006-01-02", strings.TrimSpace(examDateStr)); err == nil {
			examDate = &parsed
		}
	}

	audit, err := c.service.StartSyllabusAudit(r.Context(), claims.UserID, examName, examDate, filename, pdfBytes, rawText)
	if err != nil {
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	reuse.Success(w, "Syllabus queued for deep background analysis", audit)
}

func (c *StudyPlannerEngineController) GetAudit(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized access")
		return
	}
	auditID := chi.URLParam(r, "auditId")
	audit, err := c.service.GetAudit(r.Context(), auditID, claims.UserID)
	if err != nil {
		reuse.Error(w, http.StatusNotFound, err.Error())
		return
	}
	reuse.Success(w, "Syllabus audit fetched", audit)
}

func (c *StudyPlannerEngineController) GetLatestAudit(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized access")
		return
	}
	audit, err := c.service.GetLatestAudit(r.Context(), claims.UserID)
	if err != nil {
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}
	reuse.Success(w, "Latest syllabus audit fetched", audit)
}

func (c *StudyPlannerEngineController) UpdateTopicStatuses(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized access")
		return
	}
	auditID := chi.URLParam(r, "auditId")
	var req dto.UpdateSyllabusTopicsRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		reuse.Error(w, http.StatusBadRequest, "invalid request body")
		return
	}
	audit, err := c.service.UpdateTopicStatuses(r.Context(), auditID, claims.UserID, req)
	if err != nil {
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}
	reuse.Success(w, "Syllabus topic statuses updated", audit)
}

func (c *StudyPlannerEngineController) SavePreferences(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized access")
		return
	}
	var req dto.SavePlannerPreferencesRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		reuse.Error(w, http.StatusBadRequest, "invalid request body")
		return
	}
	pref, err := c.service.SavePreferences(r.Context(), claims.UserID, req)
	if err != nil {
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}
	reuse.Success(w, "Planner preferences saved permanently", pref)
}

func (c *StudyPlannerEngineController) GetPreferences(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized access")
		return
	}
	pref, err := c.service.GetPreferences(r.Context(), claims.UserID)
	if err != nil {
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}
	reuse.Success(w, "Planner preferences fetched", pref)
}

func (c *StudyPlannerEngineController) GenerateTimetable(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized access")
		return
	}
	var req dto.GenerateTimetableRequest
	_ = json.NewDecoder(r.Body).Decode(&req)

	overview, err := c.service.GenerateTimetable(r.Context(), claims.UserID, req)
	if err != nil {
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}
	reuse.Success(w, "Personalized timetable generated and saved", overview)
}

func (c *StudyPlannerEngineController) GetOverview(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized access")
		return
	}
	overview, err := c.service.GetOverview(r.Context(), claims.UserID)
	if err != nil {
		reuse.Error(w, http.StatusInternalServerError, err.Error())
		return
	}
	reuse.Success(w, "Timetable overview fetched", overview)
}

func (c *StudyPlannerEngineController) UpdateSlot(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized access")
		return
	}
	slotID := chi.URLParam(r, "slotId")
	var req dto.UpdateTimetableSlotRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		reuse.Error(w, http.StatusBadRequest, "invalid request body")
		return
	}
	slot, err := c.service.UpdateSlotExecution(r.Context(), claims.UserID, slotID, req)
	if err != nil {
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}
	reuse.Success(w, "Timetable slot updated", slot)
}

func (c *StudyPlannerEngineController) Rebalance(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil {
		reuse.Error(w, http.StatusUnauthorized, "unauthorized access")
		return
	}
	var req dto.RebalanceTimetableRequest
	_ = json.NewDecoder(r.Body).Decode(&req)

	overview, err := c.service.RebalanceTimetable(r.Context(), claims.UserID, req)
	if err != nil {
		reuse.Error(w, http.StatusBadRequest, err.Error())
		return
	}
	reuse.Success(w, "Timetable rebalanced cleanly", overview)
}
