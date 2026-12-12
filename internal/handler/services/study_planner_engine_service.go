package services

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"goProjectStructure/internal/handler/dto"
	"goProjectStructure/internal/handler/model"
	"goProjectStructure/internal/handler/repository"
	"goProjectStructure/internal/reuse/ai"

	"go.uber.org/zap"
)

// StudyPlannerEngineService orchestrates background PDF syllabus auditing,
// pre-timetable Q&A preferences, deterministic time-blocked scheduling, and adaptive rebalancing.
type StudyPlannerEngineService interface {
	StartSyllabusAudit(ctx context.Context, userID, examName string, examDate *time.Time, filename string, pdfBytes []byte, rawText string) (*model.SyllabusAudit, error)
	GetAudit(ctx context.Context, auditID, userID string) (*model.SyllabusAudit, error)
	GetLatestAudit(ctx context.Context, userID string) (*model.SyllabusAudit, error)
	UpdateTopicStatuses(ctx context.Context, auditID, userID string, req dto.UpdateSyllabusTopicsRequest) (*model.SyllabusAudit, error)

	SavePreferences(ctx context.Context, userID string, req dto.SavePlannerPreferencesRequest) (*model.PlannerPreferences, error)
	GetPreferences(ctx context.Context, userID string) (*model.PlannerPreferences, error)

	GenerateTimetable(ctx context.Context, userID string, req dto.GenerateTimetableRequest) (*dto.TimetableOverviewResponse, error)
	GetOverview(ctx context.Context, userID string) (*dto.TimetableOverviewResponse, error)
	UpdateSlotExecution(ctx context.Context, userID, slotID string, req dto.UpdateTimetableSlotRequest) (*model.StudyTimetableSlot, error)
	RebalanceTimetable(ctx context.Context, userID string, req dto.RebalanceTimetableRequest) (*dto.TimetableOverviewResponse, error)
}

type studyPlannerEngineService struct {
	repo          repository.StudyPlannerEngineRepository
	cognitiveRepo repository.CognitiveRepository
	orchestrator  *ai.Orchestrator
	logger        *zap.Logger
}

// NewStudyPlannerEngineService constructs a StudyPlannerEngineService.
func NewStudyPlannerEngineService(
	repo repository.StudyPlannerEngineRepository,
	cognitiveRepo repository.CognitiveRepository,
	orchestrator *ai.Orchestrator,
	logger *zap.Logger,
) StudyPlannerEngineService {
	return &studyPlannerEngineService{
		repo:          repo,
		cognitiveRepo: cognitiveRepo,
		orchestrator:  orchestrator,
		logger:        logger,
	}
}

func (s *studyPlannerEngineService) StartSyllabusAudit(
	ctx context.Context,
	userID, examName string,
	examDate *time.Time,
	filename string,
	pdfBytes []byte,
	rawText string,
) (*model.SyllabusAudit, error) {
	if userID == "" || userID == "guest-user" {
		return nil, fmt.Errorf("please sign in to save and audit your syllabus permanently")
	}
	if len(pdfBytes) == 0 && strings.TrimSpace(rawText) == "" {
		return nil, fmt.Errorf("please upload a syllabus PDF or paste syllabus text")
	}

	resolvedExam := strings.TrimSpace(examName)
	var cogProfile *model.CognitiveProfile
	if s.cognitiveRepo != nil {
		if p, err := s.cognitiveRepo.GetByUserID(ctx, userID); err == nil && p != nil {
			cogProfile = p
			if resolvedExam == "" {
				resolvedExam = p.TargetExam
			}
		}
	}
	if resolvedExam == "" {
		resolvedExam = "Target Competitive / University Exam"
	}

	audit := &model.SyllabusAudit{
		UserID:          userID,
		ExamName:        resolvedExam,
		ExamDate:        examDate,
		SourceFilename:  filename,
		FileSizeBytes:   int64(len(pdfBytes)),
		Status:          "processing",
		ProgressPct:     15,
		ProgressMessage: "Syllabus queued for deep background analysis...",
	}
	if err := s.repo.CreateAudit(ctx, audit); err != nil {
		return nil, err
	}

	// Detached background worker so HTTP request returns immediately
	go s.runBackgroundAudit(audit.ID, userID, resolvedExam, pdfBytes, rawText, cogProfile)

	return audit, nil
}

type aiAuditPayload struct {
	Summary string `json:"summary"`
	Topics  []struct {
		UnitName          string  `json:"unit_name"`
		TopicName         string  `json:"topic_name"`
		Weightage         string  `json:"weightage"`
		EstimatedMarksPct float64 `json:"estimated_marks_pct"`
		EstimatedHours    float64 `json:"estimated_hours"`
		PrerequisiteTopic string  `json:"prerequisite_topic"`
	} `json:"topics"`
}

func (s *studyPlannerEngineService) runBackgroundAudit(
	auditID, userID, examName string,
	pdfBytes []byte,
	rawText string,
	cogProfile *model.CognitiveProfile,
) {
	bgCtx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	_ = s.repo.UpdateAuditProgress(bgCtx, auditID, 35, "Extracting units, chapters, and exam weightage...")

	if s.orchestrator == nil {
		_ = s.repo.FailAudit(bgCtx, auditID, "AI orchestrator is not configured")
		return
	}

	academicLevel := "Undergraduate / Competitive"
	customDirectives := ""
	if cogProfile != nil {
		if strings.TrimSpace(cogProfile.AcademicLevel) != "" {
			academicLevel = cogProfile.AcademicLevel
		}
		customDirectives = strings.TrimSpace(cogProfile.CustomInstructions)
	}

	systemPrompt := fmt.Sprintf(`You are an expert Academic Syllabus Auditor for %s (%s).
Analyze the provided syllabus document thoroughly and extract EVERY real unit and topic without inventing outside topics.
For each topic, estimate:
- unit_name: Broad subject/unit name
- topic_name: Specific chapter/topic title
- weightage: "high", "medium", or "low" based on %s exam trends
- estimated_marks_pct: Approximate percentage weightage (e.g. 8.5)
- estimated_hours: Realistic hours needed to learn + practice + PYQs (e.g. 3.5)
- prerequisite_topic: Topic that should be studied before this, or ""

Respond ONLY with valid JSON matching this exact schema:
{
  "summary": "2-sentence crisp audit summary",
  "topics": [
    {
      "unit_name": "string",
      "topic_name": "string",
      "weightage": "high|medium|low",
      "estimated_marks_pct": 5.0,
      "estimated_hours": 3.0,
      "prerequisite_topic": ""
    }
  ]
}`, examName, academicLevel, examName)

	if customDirectives != "" {
		systemPrompt += fmt.Sprintf("\nStudent Custom Directive: %s", customDirectives)
	}

	userPrompt := fmt.Sprintf("Perform a complete, deep syllabus audit for exam: %s.", examName)
	if strings.TrimSpace(rawText) != "" {
		trimmed := strings.TrimSpace(rawText)
		if len(trimmed) > 24000 {
			trimmed = trimmed[:24000]
		}
		userPrompt += "\n\nSYLLABUS CONTENT:\n" + trimmed
	}

	_ = s.repo.UpdateAuditProgress(bgCtx, auditID, 60, "Auditing topic weightage & prerequisite order...")

	var rawResp string
	var err error
	if len(pdfBytes) > 0 {
		rawResp, err = s.orchestrator.GenerateVisionWithModel(
			bgCtx, "google", "gemini-2.5-flash", systemPrompt, userPrompt, pdfBytes, "application/pdf",
		)
	} else {
		rawResp, err = s.orchestrator.GenerateTextWithModel(
			bgCtx, "google", "gemini-2.5-flash", systemPrompt, userPrompt,
		)
	}
	if err != nil {
		s.logger.Error("Background syllabus PDF audit failed", zap.Error(err), zap.String("audit_id", auditID))
		_ = s.repo.FailAudit(bgCtx, auditID, fmt.Sprintf("AI audit failed: %v", err))
		return
	}

	_ = s.repo.UpdateAuditProgress(bgCtx, auditID, 85, "Mapping weak/strong topics & saving to database...")

	cleaned := extractJSONObject(rawResp)
	var parsed aiAuditPayload
	if err := json.Unmarshal([]byte(cleaned), &parsed); err != nil || len(parsed.Topics) == 0 {
		s.logger.Error("Failed to parse AI syllabus JSON", zap.Error(err), zap.String("raw", cleaned))
		_ = s.repo.FailAudit(bgCtx, auditID, "Could not parse structured syllabus topics from PDF. Please ensure the PDF is readable.")
		return
	}

	weakSet := make(map[string]bool)
	strongSet := make(map[string]bool)
	if cogProfile != nil {
		for _, w := range cogProfile.WeakTopics {
			weakSet[strings.ToLower(strings.TrimSpace(w))] = true
		}
		for _, st := range cogProfile.StrongTopics {
			strongSet[strings.ToLower(strings.TrimSpace(st))] = true
		}
	}

	topics := make([]model.SyllabusTopic, 0, len(parsed.Topics))
	var totalHours float64
	for _, pt := range parsed.Topics {
		name := strings.TrimSpace(pt.TopicName)
		if name == "" {
			continue
		}
		w := strings.ToLower(strings.TrimSpace(pt.Weightage))
		if w != "high" && w != "medium" && w != "low" {
			w = "medium"
		}
		hrs := pt.EstimatedHours
		if hrs <= 0 {
			hrs = 2.0
		}
		totalHours += hrs

		status := "remaining"
		mastery := 0
		lowerName := strings.ToLower(name)
		for wk := range weakSet {
			if wk != "" && (strings.Contains(lowerName, wk) || strings.Contains(wk, lowerName)) {
				status = "weak"
				mastery = 25
				break
			}
		}
		if status == "remaining" {
			for sk := range strongSet {
				if sk != "" && (strings.Contains(lowerName, sk) || strings.Contains(sk, lowerName)) {
					status = "strong"
					mastery = 75
					break
				}
			}
		}

		topics = append(topics, model.SyllabusTopic{
			AuditID:           auditID,
			UserID:            userID,
			UnitName:          strings.TrimSpace(pt.UnitName),
			TopicName:         name,
			Weightage:         w,
			EstimatedMarksPct: pt.EstimatedMarksPct,
			EstimatedHours:    hrs,
			PrerequisiteTopic: strings.TrimSpace(pt.PrerequisiteTopic),
			UserStatus:        status,
			MasteryPct:        mastery,
		})
	}

	storedRaw := strings.TrimSpace(rawText)
	if storedRaw == "" {
		storedRaw = fmt.Sprintf("[PDF analyzed via Gemini Multimodal: %d topics extracted]", len(topics))
	}

	if err := s.repo.CompleteAudit(bgCtx, auditID, storedRaw, parsed.Summary, totalHours, topics); err != nil {
		_ = s.repo.FailAudit(bgCtx, auditID, fmt.Sprintf("Database save failed: %v", err))
	}
}

func extractJSONObject(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "```json")
	s = strings.TrimPrefix(s, "```")
	s = strings.TrimSuffix(s, "```")
	s = strings.TrimSpace(s)
	start := strings.Index(s, "{")
	end := strings.LastIndex(s, "}")
	if start >= 0 && end > start {
		return s[start : end+1]
	}
	return s
}

func (s *studyPlannerEngineService) GetAudit(ctx context.Context, auditID, userID string) (*model.SyllabusAudit, error) {
	return s.repo.GetAuditByID(ctx, auditID, userID)
}

func (s *studyPlannerEngineService) GetLatestAudit(ctx context.Context, userID string) (*model.SyllabusAudit, error) {
	return s.repo.GetLatestAuditByUser(ctx, userID)
}

func (s *studyPlannerEngineService) UpdateTopicStatuses(ctx context.Context, auditID, userID string, req dto.UpdateSyllabusTopicsRequest) (*model.SyllabusAudit, error) {
	if len(req.Topics) == 0 {
		return s.repo.GetAuditByID(ctx, auditID, userID)
	}
	updates := make([]struct {
		TopicID    string
		UserStatus string
		MasteryPct *int
	}, 0, len(req.Topics))
	for _, t := range req.Topics {
		st := strings.ToLower(strings.TrimSpace(t.UserStatus))
		switch st {
		case "remaining", "in_progress", "weak", "strong", "done":
		default:
			st = "remaining"
		}
		updates = append(updates, struct {
			TopicID    string
			UserStatus string
			MasteryPct *int
		}{
			TopicID:    t.TopicID,
			UserStatus: st,
			MasteryPct: t.MasteryPct,
		})
	}
	if err := s.repo.UpdateTopicStatuses(ctx, auditID, userID, updates); err != nil {
		return nil, err
	}
	return s.repo.GetAuditByID(ctx, auditID, userID)
}

func (s *studyPlannerEngineService) SavePreferences(ctx context.Context, userID string, req dto.SavePlannerPreferencesRequest) (*model.PlannerPreferences, error) {
	if userID == "" || userID == "guest-user" {
		return nil, fmt.Errorf("please sign in to save planner preferences")
	}
	weekday := req.WeekdayHours
	if weekday <= 0 {
		weekday = 3.5
	}
	weekend := req.WeekendHours
	if weekend <= 0 {
		weekend = 6.0
	}
	sessionMins := req.SessionMinutes
	if sessionMins <= 0 {
		sessionMins = 50
	}
	strategy := strings.TrimSpace(req.PriorityStrategy)
	if strategy == "" {
		strategy = "weak_high_weightage_first"
	}
	pref := &model.PlannerPreferences{
		UserID:           userID,
		AuditID:          req.AuditID,
		WeekdayHours:     weekday,
		WeekendHours:     weekend,
		PreferredWindows: req.PreferredWindows,
		BlockedWindows:   req.BlockedWindows,
		SessionMinutes:   sessionMins,
		PriorityStrategy: strategy,
		MockDay:          strings.TrimSpace(req.MockDay),
		CustomNotes:      strings.TrimSpace(req.CustomNotes),
		RawQA:            req.RawQA,
	}
	if err := s.repo.SavePreferences(ctx, pref); err != nil {
		return nil, err
	}
	return pref, nil
}

func (s *studyPlannerEngineService) GetPreferences(ctx context.Context, userID string) (*model.PlannerPreferences, error) {
	return s.repo.GetActivePreferences(ctx, userID)
}

func (s *studyPlannerEngineService) GenerateTimetable(ctx context.Context, userID string, req dto.GenerateTimetableRequest) (*dto.TimetableOverviewResponse, error) {
	if userID == "" || userID == "guest-user" {
		return nil, fmt.Errorf("please sign in to generate your personalized timetable")
	}

	var audit *model.SyllabusAudit
	var err error
	if strings.TrimSpace(req.AuditID) != "" {
		audit, err = s.repo.GetAuditByID(ctx, req.AuditID, userID)
	} else {
		audit, err = s.repo.GetLatestAuditByUser(ctx, userID)
	}
	if err != nil || audit == nil {
		return nil, fmt.Errorf("please upload and audit a syllabus PDF first")
	}
	if audit.Status != "ready" {
		return nil, fmt.Errorf("syllabus audit is still %s; please wait a moment", audit.Status)
	}

	pref, _ := s.repo.GetActivePreferences(ctx, userID)
	if pref == nil {
		pref = &model.PlannerPreferences{
			UserID:           userID,
			WeekdayHours:     3.5,
			WeekendHours:     6.0,
			PreferredWindows: []string{"early_morning", "evening"},
			SessionMinutes:   50,
			PriorityStrategy: "weak_high_weightage_first",
			MockDay:          "Sunday",
		}
	}

	// Strictly filter to audited PDF syllabus topics that are NOT marked done
	activeTopics := make([]model.SyllabusTopic, 0, len(audit.Topics))
	for _, t := range audit.Topics {
		if t.UserStatus != "done" {
			activeTopics = append(activeTopics, t)
		}
	}
	if len(activeTopics) == 0 {
		return nil, fmt.Errorf("all syllabus topics are already marked done")
	}

	// Sort topics according to user's priority strategy + exam weightage
	sortTopicsForSchedule(activeTopics, pref.PriorityStrategy)

	now := time.Now()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	horizonDays := req.DaysAhead
	if horizonDays <= 0 {
		horizonDays = 21
	}
	if req.ExamDate != "" {
		if ed, parseErr := time.Parse("2006-01-02", req.ExamDate); parseErr == nil {
			diff := int(ed.Sub(today).Hours() / 24)
			if diff > 0 && diff < horizonDays {
				horizonDays = diff
			}
		}
	} else if audit.ExamDate != nil {
		diff := int(audit.ExamDate.Sub(today).Hours() / 24)
		if diff > 0 && diff < horizonDays {
			horizonDays = diff
		}
	}
	if horizonDays < 1 {
		horizonDays = 7
	}

	slots := buildDeterministicTimetable(userID, audit.ID, activeTopics, pref, today, horizonDays)
	if err := s.repo.ReplaceFutureSlots(ctx, userID, audit.ID, today, slots); err != nil {
		return nil, err
	}

	return s.GetOverview(ctx, userID)
}

func sortTopicsForSchedule(topics []model.SyllabusTopic, strategy string) {
	weightScore := func(w string) int {
		switch w {
		case "high":
			return 3
		case "medium":
			return 2
		default:
			return 1
		}
	}
	statusScore := func(st string) int {
		switch strategy {
		case "fast_completion":
			if st == "in_progress" {
				return 4
			}
			if st == "remaining" {
				return 3
			}
			if st == "weak" {
				return 2
			}
			return 1
		case "balanced":
			if st == "in_progress" || st == "weak" {
				return 3
			}
			return 2
		default: // weak_high_weightage_first
			if st == "weak" {
				return 4
			}
			if st == "in_progress" {
				return 3
			}
			if st == "remaining" {
				return 2
			}
			return 1
		}
	}

	sort.SliceStable(topics, func(i, j int) bool {
		si := statusScore(topics[i].UserStatus)*10 + weightScore(topics[i].Weightage)*3
		sj := statusScore(topics[j].UserStatus)*10 + weightScore(topics[j].Weightage)*3
		if si != sj {
			return si > sj
		}
		return topics[i].SortOrder < topics[j].SortOrder
	})
}

type studyBlock struct {
	topic     model.SyllabusTopic
	focusArea string
	minutes   int
}

func buildDeterministicTimetable(
	userID, auditID string,
	topics []model.SyllabusTopic,
	pref *model.PlannerPreferences,
	startDate time.Time,
	horizonDays int,
) []model.StudyTimetableSlot {
	sessionMins := pref.SessionMinutes
	if sessionMins < 20 {
		sessionMins = 50
	}

	// Expand each topic into realistic study blocks (Theory, Practice/Numericals, PYQ Active Recall)
	var queue []studyBlock
	for _, t := range topics {
		totalMins := int(t.EstimatedHours * 60)
		if totalMins < sessionMins {
			totalMins = sessionMins
		}
		if t.UserStatus == "strong" {
			// Strong topics only need quick PYQ + Spaced Review
			queue = append(queue, studyBlock{topic: t, focusArea: "PYQ Active Recall", minutes: sessionMins})
			continue
		}
		blocksNeeded := (totalMins + sessionMins - 1) / sessionMins
		if blocksNeeded > 4 {
			blocksNeeded = 4
		}
		for b := 0; b < blocksNeeded; b++ {
			fa := "Theory & Concept"
			if t.UserStatus == "weak" && b == 0 {
				fa = "Foundation & Weak Fix"
			} else if b == blocksNeeded-1 {
				fa = "PYQ Active Recall"
			} else if b%2 == 1 {
				fa = "Practice & Numericals"
			}
			queue = append(queue, studyBlock{topic: t, focusArea: fa, minutes: sessionMins})
		}
	}

	windowStartMins := resolvePreferredStartMinutes(pref.PreferredWindows)
	blockedRanges := parseBlockedRanges(pref.BlockedWindows)

	var result []model.StudyTimetableSlot
	qIdx := 0

	for d := 0; d < horizonDays && qIdx < len(queue); d++ {
		dayDate := startDate.AddDate(0, 0, d)
		isWeekend := dayDate.Weekday() == time.Saturday || dayDate.Weekday() == time.Sunday
		dailyHours := pref.WeekdayHours
		if isWeekend {
			dailyHours = pref.WeekendHours
		}
		dailyBudgetMins := int(dailyHours * 60)
		if dailyBudgetMins < sessionMins {
			dailyBudgetMins = sessionMins
		}

		var usedToday [][2]int

		// Mock Test slot on user's chosen mock day
		if pref.MockDay != "" && strings.EqualFold(dayDate.Weekday().String(), pref.MockDay) && dailyBudgetMins >= 90 {
			startM := findNextFreeMinute(windowStartMins[0], 90, blockedRanges, usedToday)
			if startM >= 0 {
				result = append(result, model.StudyTimetableSlot{
					AuditID:        &auditID,
					UserID:         userID,
					SlotDate:       dayDate,
					StartTime:      formatHHMM(startM),
					EndTime:        formatHHMM(startM + 90),
					PlannedMinutes: 90,
					TopicName:      "Full Syllabus / Unit Mock Test + Error Audit",
					UnitName:       "Mock & Assessment",
					FocusArea:      "Mock Test",
					Priority:       "high",
					Weightage:      "high",
					Status:         "pending",
				})
				usedToday = append(usedToday, [2]int{startM, startM + 90 + 15}) // 15 min cooldown after mock
				dailyBudgetMins -= 90
			}
		}

		winPtr := 0
		cursor := windowStartMins[0]

		for dailyBudgetMins >= sessionMins && qIdx < len(queue) {
			blk := queue[qIdx]
			slotStart := findNextFreeMinute(cursor, blk.minutes, blockedRanges, usedToday)
			if slotStart < 0 || slotStart+blk.minutes > 23*60+45 {
				winPtr++
				if winPtr >= len(windowStartMins) {
					break
				}
				cursor = windowStartMins[winPtr]
				continue
			}

			topicID := blk.topic.ID
			prio := "medium"
			if blk.topic.UserStatus == "weak" || blk.topic.Weightage == "high" {
				prio = "high"
			}

			result = append(result, model.StudyTimetableSlot{
				AuditID:        &auditID,
				TopicID:        &topicID,
				UserID:         userID,
				SlotDate:       dayDate,
				StartTime:      formatHHMM(slotStart),
				EndTime:        formatHHMM(slotStart + blk.minutes),
				PlannedMinutes: blk.minutes,
				TopicName:      blk.topic.TopicName,
				UnitName:       blk.topic.UnitName,
				FocusArea:      blk.focusArea,
				Priority:       prio,
				Weightage:      blk.topic.Weightage,
				Status:         "pending",
			})

			usedToday = append(usedToday, [2]int{slotStart, slotStart + blk.minutes + 10}) // 10 min break
			cursor = slotStart + blk.minutes + 10
			dailyBudgetMins -= blk.minutes
			qIdx++
		}
	}

	return result
}

func resolvePreferredStartMinutes(windows []string) []int {
	mapping := map[string]int{
		"early_morning": 5*60 + 30,  // 05:30
		"morning":       9 * 60,     // 09:00
		"afternoon":     14 * 60,    // 14:00
		"evening":       16*60 + 30, // 16:30
		"night_owl":     20*60 + 30, // 20:30
	}
	var starts []int
	for _, w := range windows {
		if m, ok := mapping[strings.ToLower(strings.TrimSpace(w))]; ok {
			starts = append(starts, m)
		}
	}
	if len(starts) == 0 {
		return []int{6 * 60, 17 * 60, 20*60 + 30}
	}
	sort.Ints(starts)
	return starts
}

func parseBlockedRanges(blocked []string) [][2]int {
	var ranges [][2]int
	for _, b := range blocked {
		parts := strings.Split(strings.TrimSpace(b), "-")
		if len(parts) != 2 {
			continue
		}
		s := parseHHMM(parts[0])
		e := parseHHMM(parts[1])
		if s >= 0 && e > s {
			ranges = append(ranges, [2]int{s, e})
		}
	}
	return ranges
}

func parseHHMM(v string) int {
	p := strings.Split(strings.TrimSpace(v), ":")
	if len(p) != 2 {
		return -1
	}
	h, err1 := strconv.Atoi(p[0])
	m, err2 := strconv.Atoi(p[1])
	if err1 != nil || err2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return -1
	}
	return h*60 + m
}

func formatHHMM(totalMins int) string {
	h := (totalMins / 60) % 24
	m := totalMins % 60
	return fmt.Sprintf("%02d:%02d", h, m)
}

func findNextFreeMinute(startFrom, dur int, blocked, used [][2]int) int {
	candidate := startFrom
	for candidate+dur <= 23*60+45 {
		end := candidate + dur
		conflict := false
		for _, r := range blocked {
			if candidate < r[1] && end > r[0] {
				candidate = r[1] + 5
				conflict = true
				break
			}
		}
		if conflict {
			continue
		}
		for _, r := range used {
			if candidate < r[1] && end > r[0] {
				candidate = r[1]
				conflict = true
				break
			}
		}
		if !conflict {
			return candidate
		}
	}
	return -1
}

func (s *studyPlannerEngineService) GetOverview(ctx context.Context, userID string) (*dto.TimetableOverviewResponse, error) {
	audit, _ := s.repo.GetLatestAuditByUser(ctx, userID)
	pref, _ := s.repo.GetActivePreferences(ctx, userID)

	now := time.Now()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	allSlots, err := s.repo.ListSlotsByUser(ctx, userID, today.AddDate(0, 0, -7), today.AddDate(0, 0, 21))
	if err != nil {
		return nil, err
	}

	resp := &dto.TimetableOverviewResponse{
		Audit:         audit,
		Preferences:   pref,
		TodaySlots:    []model.StudyTimetableSlot{},
		UpcomingSlots: []model.StudyTimetableSlot{},
	}

	if audit != nil {
		resp.TotalTopics = len(audit.Topics)
		for _, t := range audit.Topics {
			if t.UserStatus == "done" {
				resp.CompletedTopics++
			}
			if t.UserStatus == "weak" {
				resp.WeakTopicsCount++
			}
			if t.Weightage == "high" {
				resp.HighYieldCount++
			}
			resp.TotalStudyMins += t.ActualMinutesSpent
		}
	}

	todayStr := today.Format("2006-01-02")
	for _, sl := range allSlots {
		slDateStr := sl.SlotDate.Format("2006-01-02")
		if slDateStr == todayStr {
			resp.TodaySlots = append(resp.TodaySlots, sl)
		} else if sl.SlotDate.After(today) {
			resp.UpcomingSlots = append(resp.UpcomingSlots, sl)
		}

		switch sl.Status {
		case "completed":
			resp.CompletedSlots++
		case "pending":
			if sl.SlotDate.Before(today) {
				resp.MissedSlotsCount++
			} else {
				resp.PendingSlots++
			}
		case "missed":
			resp.MissedSlotsCount++
		}
	}

	return resp, nil
}

func (s *studyPlannerEngineService) UpdateSlotExecution(ctx context.Context, userID, slotID string, req dto.UpdateTimetableSlotRequest) (*model.StudyTimetableSlot, error) {
	slot, err := s.repo.GetSlotByID(ctx, slotID, userID)
	if err != nil {
		return nil, fmt.Errorf("timetable slot not found")
	}

	if req.Status != "" {
		slot.Status = req.Status
	}
	var addedMins int
	if req.ActualMinutes != nil && *req.ActualMinutes > 0 {
		addedMins = *req.ActualMinutes
		slot.ActualMinutes += addedMins
	} else if slot.Status == "completed" && slot.ActualMinutes == 0 {
		addedMins = slot.PlannedMinutes
		slot.ActualMinutes = slot.PlannedMinutes
	}
	if req.QuizScorePct != nil {
		slot.QuizScorePct = req.QuizScorePct
	}
	if slot.Status == "completed" {
		now := time.Now()
		slot.CompletedAt = &now
	}

	var logEntry *model.StudySessionLog
	if addedMins > 0 {
		compType := req.CompletionType
		if compType == "" {
			compType = "completed"
		}
		now := time.Now()
		logEntry = &model.StudySessionLog{
			UserID:          userID,
			SlotID:          &slot.ID,
			TopicID:         slot.TopicID,
			StartedAt:       now.Add(-time.Duration(addedMins) * time.Minute),
			EndedAt:         now,
			DurationMinutes: addedMins,
			CompletionType:  compType,
			Notes:           req.Notes,
		}
	}

	if err := s.repo.UpdateSlotExecution(ctx, slot, logEntry); err != nil {
		return nil, err
	}
	return slot, nil
}

func (s *studyPlannerEngineService) RebalanceTimetable(ctx context.Context, userID string, req dto.RebalanceTimetableRequest) (*dto.TimetableOverviewResponse, error) {
	now := time.Now()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	backlog, err := s.repo.ListBacklogSlots(ctx, userID, req.AuditID, today)
	if err != nil {
		return nil, err
	}
	rescheduledCount, _ := s.repo.MarkBacklogSlotsRescheduled(ctx, userID, req.AuditID, today)

	// Re-generate future schedule prioritizing missed/low-score topics cleanly
	genResp, err := s.GenerateTimetable(ctx, userID, dto.GenerateTimetableRequest{
		AuditID:   req.AuditID,
		DaysAhead: 21,
	})
	if err != nil {
		return nil, err
	}

	reason := strings.TrimSpace(req.TriggerReason)
	if reason == "" {
		reason = "manual_rebalance"
	}
	var auditPtr *string
	if req.AuditID != "" {
		auditPtr = &req.AuditID
	}
	affected := len(backlog)
	if rescheduledCount > affected {
		affected = rescheduledCount
	}
	_ = s.repo.InsertRebalanceLog(ctx, &model.TimetableRebalanceLog{
		UserID:             userID,
		AuditID:            auditPtr,
		TriggerReason:      reason,
		AffectedSlotsCount: affected,
		Details: map[string]interface{}{
			"rebalanced_at":     now.Format(time.RFC3339),
			"backlog_items":     len(backlog),
			"rescheduled_slots": rescheduledCount,
		},
	})

	return genResp, nil
}
