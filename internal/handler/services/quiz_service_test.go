package services

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"goProjectStructure/internal/handler/dto"
	"goProjectStructure/internal/handler/model"
	"goProjectStructure/internal/reuse/ai"
)

type mockQuizRepo struct {
	quizzes        map[string]*model.Quiz
	attempts       []*model.QuizAttempt
	saveAttemptErr error
}

func (m *mockQuizRepo) CreateQuizWithQuestions(ctx context.Context, quiz *model.Quiz, questions []*model.QuizQuestion) error {
	quiz.ID = "quiz-101"
	quiz.CreatedAt = time.Now()
	for i, q := range questions {
		q.ID = "q-" + string(rune('1'+i))
		q.QuizID = quiz.ID
	}
	quiz.Questions = questions
	m.quizzes[quiz.ID] = quiz
	return nil
}

func (m *mockQuizRepo) AddQuestionsToQuiz(_ context.Context, quizID string, questions []*model.QuizQuestion) error {
	if q, ok := m.quizzes[quizID]; ok {
		q.Questions = append(q.Questions, questions...)
	}
	return nil
}

func (m *mockQuizRepo) UpdateQuizTotalQuestions(_ context.Context, quizID string, totalQuestions int) error {
	if q, ok := m.quizzes[quizID]; ok {
		q.TotalQuestions = totalQuestions
	}
	return nil
}

func (m *mockQuizRepo) GetQuizByID(ctx context.Context, id, userID string) (*model.Quiz, error) {
	q, ok := m.quizzes[id]
	if !ok || q.UserID != userID {
		return nil, nil
	}
	return q, nil
}

func (m *mockQuizRepo) ListQuizzesByUser(ctx context.Context, userID string) ([]*model.Quiz, error) {
	list := []*model.Quiz{}
	for _, q := range m.quizzes {
		if q.UserID == userID {
			list = append(list, q)
		}
	}
	return list, nil
}

func (m *mockQuizRepo) SaveAttempt(ctx context.Context, attempt *model.QuizAttempt) error {
	if m.saveAttemptErr != nil {
		return m.saveAttemptErr
	}
	attempt.ID = "att-1"
	m.attempts = append(m.attempts, attempt)
	return nil
}

func (m *mockQuizRepo) DeleteQuiz(ctx context.Context, id, userID string) error {
	delete(m.quizzes, id)
	return nil
}

func (m *mockQuizRepo) ListAttemptsByUser(ctx context.Context, userID, quizID string) ([]*model.QuizAttempt, error) {
	return m.attempts, nil
}

type mockCognitiveRepo struct {
	profiles map[string]*model.CognitiveProfile
}

func (m *mockCognitiveRepo) GetByUserID(ctx context.Context, userID string) (*model.CognitiveProfile, error) {
	p, ok := m.profiles[userID]
	if !ok {
		p = &model.CognitiveProfile{
			UserID:            userID,
			TargetExam:        "JEE Advanced",
			AcademicLevel:     "Grade 12",
			WeakTopics:        []string{"Rotational Dynamics"},
			StrongTopics:      []string{"Kinematics"},
			StudyStreakDays:   3,
			TotalQuizzesTaken: 2,
			AverageQuizScore:  80.0,
		}
		m.profiles[userID] = p
	}
	return p, nil
}

func (m *mockCognitiveRepo) Upsert(ctx context.Context, p *model.CognitiveProfile) error {
	m.profiles[p.UserID] = p
	return nil
}

func (m *mockCognitiveRepo) RecordQuizResult(ctx context.Context, userID string, percentage float64, weak, strong, traps []string) (*model.CognitiveProfile, error) {
	p, _ := m.GetByUserID(ctx, userID)
	p.TotalQuizzesTaken++
	p.AverageQuizScore = (p.AverageQuizScore + percentage) / 2.0
	p.WeakTopics = append(p.WeakTopics, weak...)
	p.StrongTopics = append(p.StrongTopics, strong...)
	p.StudyStreakDays++
	return p, nil
}

func (m *mockCognitiveRepo) RecordActivity(ctx context.Context, userID, activityType, topic string, durationMinutes int) (*model.CognitiveProfile, error) {
	p, _ := m.GetByUserID(ctx, userID)
	p.TotalStudyMinutes += durationMinutes
	return p, nil
}

func (m *mockCognitiveRepo) PromoteTopic(ctx context.Context, userID, topic string) (*model.CognitiveProfile, error) {
	p, _ := m.GetByUserID(ctx, userID)
	p.StrongTopics = append(p.StrongTopics, topic)
	return p, nil
}

func (m *mockCognitiveRepo) DemoteTopic(ctx context.Context, userID, topic string) (*model.CognitiveProfile, error) {
	p, _ := m.GetByUserID(ctx, userID)
	p.WeakTopics = append(p.WeakTopics, topic)
	return p, nil
}

func (m *mockCognitiveRepo) DeleteTopic(ctx context.Context, userID, topic string) (*model.CognitiveProfile, error) {
	p, _ := m.GetByUserID(ctx, userID)
	return p, nil
}

func (m *mockCognitiveRepo) SaveDiagnosis(ctx context.Context, userID, summary string, readinessScore int, topicMastery map[string]int, traps, recommendedActions []string) (*model.CognitiveProfile, error) {
	p, _ := m.GetByUserID(ctx, userID)
	p.AISummary = summary
	p.ReadinessScore = readinessScore
	p.TopicMastery = topicMastery
	p.RecommendedActions = recommendedActions
	return p, nil
}

func (m *mockCognitiveRepo) GetCurriculum(ctx context.Context, examCode string) (*model.ExamCurriculum, error) {
	return nil, nil
}

func (m *mockCognitiveRepo) ListCurricula(ctx context.Context) ([]*model.ExamCurriculum, error) {
	return nil, nil
}

func TestQuizService_GenerateAndSubmitFlow(t *testing.T) {
	qRepo := &mockQuizRepo{quizzes: make(map[string]*model.Quiz)}
	cRepo := &mockCognitiveRepo{profiles: make(map[string]*model.CognitiveProfile)}

	service := NewQuizService(qRepo, cRepo, nil)
	ctx := context.Background()

	// 1. Generate Quiz
	genReq := dto.GenerateQuizRequest{
		Topic:         "Thermodynamics",
		Difficulty:    "adaptive",
		QuestionCount: 2,
	}

	quiz, err := service.GenerateQuiz(ctx, "user-1", genReq)
	if err != nil {
		t.Fatalf("failed to generate adaptive quiz: %v", err)
	}

	if quiz.ID != "quiz-101" || len(quiz.Questions) != 2 {
		t.Fatalf("unexpected quiz result: %+v", quiz)
	}

	// 2. Submit Quiz Answers (1 correct, 1 wrong)
	q1 := quiz.Questions[0]
	q2 := quiz.Questions[1]

	subReq := dto.SubmitQuizRequest{
		TimeTakenSeconds: 45,
		Answers: []dto.QuestionAnswerInput{
			{QuestionID: q1.ID, SelectedOption: q1.CorrectOptionIndex},           // Correct
			{QuestionID: q2.ID, SelectedOption: (q2.CorrectOptionIndex + 1) % 4}, // Wrong
		},
	}

	result, err := service.SubmitQuiz(ctx, quiz.ID, "user-1", subReq)
	if err != nil {
		t.Fatalf("failed to submit quiz: %v", err)
	}

	if result.Score != 1 || result.TotalScore != 2 {
		t.Errorf("expected score 1/2, got %d/%d", result.Score, result.TotalScore)
	}
	if result.Percentage != 50.0 {
		t.Errorf("expected 50%% score, got %f", result.Percentage)
	}
	if len(result.WeakAreasIdentified) == 0 {
		t.Error("expected identified weak areas for incorrect answers")
	}

	// 3. Verify cognitive profile updated
	profile, err := service.GetCognitiveProfile(ctx, "user-1")
	if err != nil {
		t.Fatalf("failed to get cognitive profile: %v", err)
	}

	if profile.StudyStreakDays < 4 {
		t.Errorf("expected updated study streak, got %d", profile.StudyStreakDays)
	}
}

func TestQuizService_GuestUserAndFallback(t *testing.T) {
	service := NewQuizService(nil, nil, nil)
	ctx := context.Background()

	// 1. Generate Quiz as Guest with 5 questions
	genReq := dto.GenerateQuizRequest{
		Topic:         "Computer Architecture",
		Difficulty:    "adaptive",
		QuestionCount: 5,
	}

	quiz, err := service.GenerateQuiz(ctx, "guest-user", genReq)
	if err != nil {
		t.Fatalf("failed to generate guest quiz: %v", err)
	}

	if quiz == nil || len(quiz.Questions) != 5 {
		t.Fatalf("expected 5 questions for guest quiz, got %v", quiz)
	}

	for i, q := range quiz.Questions {
		if q.QuestionText == "" {
			t.Errorf("question %d has empty text", i)
		}
		if len(q.Options) != 4 {
			t.Errorf("question %d does not have 4 options: %d", i, len(q.Options))
		}
		if q.Explanation == "" {
			t.Errorf("question %d has empty explanation", i)
		}
		if q.TrapWarning == "" {
			t.Errorf("question %d has empty trap warning", i)
		}
	}

	// 2. Submit Quiz as Guest
	answers := make([]dto.QuestionAnswerInput, len(quiz.Questions))
	for i, q := range quiz.Questions {
		answers[i] = dto.QuestionAnswerInput{
			QuestionID:     q.ID,
			SelectedOption: q.CorrectOptionIndex, // All correct
		}
	}

	subReq := dto.SubmitQuizRequest{
		TimeTakenSeconds: 90,
		Answers:          answers,
	}

	result, err := service.SubmitQuiz(ctx, quiz.ID, "guest-user", subReq)
	if err != nil {
		t.Fatalf("failed to submit guest quiz: %v", err)
	}

	if result.Score != 5 || result.Percentage != 100.0 {
		t.Errorf("expected 100%% score, got score=%d percentage=%f", result.Score, result.Percentage)
	}
	if len(result.Feedback) != 5 {
		t.Errorf("expected 5 feedbacks, got %d", len(result.Feedback))
	}
}

func TestQuizService_UpdateCognitiveProfile(t *testing.T) {
	cogRepo := &mockCognitiveRepo{
		profiles: map[string]*model.CognitiveProfile{
			"user-1": {
				UserID:        "user-1",
				TargetExam:    "General",
				AcademicLevel: "School",
				WeakTopics:    []string{},
				StrongTopics:  []string{},
			},
		},
	}
	service := NewQuizService(nil, cogRepo, nil)
	ctx := context.Background()

	targetExam := "JEE Advanced"
	academicLevel := "Competitive Entrance (Rank Booster)"
	weakTopics := []string{"Thermodynamics", "Optics"}
	strongTopics := []string{"Kinematics"}
	traps := []string{"Sign convention in lens formula"}

	req := dto.UpdateCognitiveProfileRequest{
		TargetExam:       &targetExam,
		AcademicLevel:    &academicLevel,
		WeakTopics:       &weakTopics,
		StrongTopics:     &strongTopics,
		ExamTrapsToWatch: &traps,
	}

	updated, err := service.UpdateCognitiveProfile(ctx, "user-1", req)
	if err != nil {
		t.Fatalf("failed to update cognitive profile: %v", err)
	}

	if updated.TargetExam != targetExam {
		t.Errorf("expected target exam %s, got %s", targetExam, updated.TargetExam)
	}
	if len(updated.WeakTopics) != 2 || updated.WeakTopics[0] != "Thermodynamics" {
		t.Errorf("expected 2 weak topics with Thermodynamics, got %v", updated.WeakTopics)
	}
	if len(updated.StrongTopics) != 1 || updated.StrongTopics[0] != "Kinematics" {
		t.Errorf("expected 1 strong topic Kinematics, got %v", updated.StrongTopics)
	}
	if len(updated.ExamTraps) != 1 {
		t.Errorf("expected 1 exam trap, got %v", updated.ExamTraps)
	}
}

func TestQuizService_ResilientAIParserAndDomainFallback(t *testing.T) {
	// 1. Verify resilient JSON parser with LaTeX and markdown wrapper
	aiRaw := "```json\n" + `{
		"questions": [
			{
				"question_text": "What is the time complexity of searching in a balanced BST?",
				"options": ["O(log N)", "O(N)", "O(1)", "O(N^2)"],
				"correct_option_index": 0,
				"explanation": "Formula: \frac{N}{2} in balanced tree gives \log_2 N.",
				"trap_warning": "Unbalanced trees degenerate to O(N).",
				"difficulty": "medium",
				"topic": "Binary Search Trees"
			}
		]
	}` + "\n```"

	parsed := parseAIQuizQuestions(aiRaw, "DSA", "medium")
	if len(parsed) != 1 {
		t.Fatalf("expected 1 question parsed from AI JSON, got %d", len(parsed))
	}
	if parsed[0].QuestionText != "What is the time complexity of searching in a balanced BST?" {
		t.Errorf("unexpected question text: %s", parsed[0].QuestionText)
	}
	if parsed[0].CorrectOptionIndex != 0 {
		t.Errorf("expected correct option index 0, got %d", parsed[0].CorrectOptionIndex)
	}

	// 2. Verify domain-aware fallback for coding topics (e.g. Python) does not return physics equations
	codingQuestions := generateDomainQuestions("Python Loops", "medium", "mcq", 3)
	if len(codingQuestions) != 3 {
		t.Fatalf("expected 3 questions, got %d", len(codingQuestions))
	}
	for _, q := range codingQuestions {
		if strings.Contains(q.QuestionText, "\\oint") || strings.Contains(q.QuestionText, "Lyapunov") {
			t.Errorf("coding fallback question contains physics equation: %s", q.QuestionText)
		}
	}
}

func TestQuizService_SubjectiveAndMixedGenerationAndGrading(t *testing.T) {
	svc := &quizService{
		quizRepo:      &mockQuizRepo{quizzes: make(map[string]*model.Quiz)},
		cognitiveRepo: &mockCognitiveRepo{profiles: make(map[string]*model.CognitiveProfile)},
		orchestrator:  nil, // tests resilient heuristic fallback
	}

	ctx := context.Background()

	// 1. Generate Subjective Quiz
	subjQuiz, err := svc.GenerateQuiz(ctx, "user-subjective-1", dto.GenerateQuizRequest{
		Topic:         "PostgreSQL Concurrency & Isolation",
		Difficulty:    "hard",
		TestType:      "subjective",
		QuestionCount: 3,
	})
	if err != nil {
		t.Fatalf("failed to generate subjective quiz: %v", err)
	}
	if subjQuiz.TestType != "subjective" {
		t.Errorf("expected test_type 'subjective', got '%s'", subjQuiz.TestType)
	}
	if len(subjQuiz.Questions) != 3 {
		t.Fatalf("expected 3 questions, got %d", len(subjQuiz.Questions))
	}
	for _, q := range subjQuiz.Questions {
		if q.QuestionType != "subjective" {
			t.Errorf("expected question_type subjective, got %s", q.QuestionType)
		}
		if q.MaxMarks <= 0 {
			t.Errorf("expected positive max_marks, got %d", q.MaxMarks)
		}
		if q.ModelAnswer == "" {
			t.Errorf("expected non-empty model_answer for question %s", q.ID)
		}
		if len(q.Rubric) == 0 {
			t.Errorf("expected rubric criteria for question %s", q.ID)
		}
	}

	// 2. Submit Subjective Answers
	answers := []dto.QuestionAnswerInput{
		{
			QuestionID:   subjQuiz.Questions[0].ID,
			QuestionType: "subjective",
			AnswerText:   "In PostgreSQL, concurrency control uses Multi-Version Concurrency Control (MVCC) and transaction isolation levels. State mutations and race conditions are mitigated using Write-Ahead Logging (WAL) and row-level locks, ensuring serializability and avoiding dirty reads.",
		},
		{
			QuestionID:   subjQuiz.Questions[1].ID,
			QuestionType: "subjective",
			AnswerText:   "Short answer.", // Too brief
		},
		{
			QuestionID:   subjQuiz.Questions[2].ID,
			QuestionType: "subjective",
			AnswerText:   "", // Blank
		},
	}

	res, err := svc.SubmitQuiz(ctx, subjQuiz.ID, "user-subjective-1", dto.SubmitQuizRequest{
		TimeTakenSeconds: 120,
		Answers:          answers,
	})
	if err != nil {
		t.Fatalf("failed to submit subjective quiz: %v", err)
	}

	if res.TotalScore <= 0 {
		t.Errorf("expected positive total score, got %d", res.TotalScore)
	}
	if len(res.Feedback) != 3 {
		t.Fatalf("expected 3 feedback items, got %d", len(res.Feedback))
	}

	// Q1: detailed answer should receive marks
	if res.Feedback[0].Score <= 0 {
		t.Errorf("expected Q1 to receive marks, got %d", res.Feedback[0].Score)
	}
	if len(res.Feedback[0].KeyPointsCovered) == 0 {
		t.Errorf("expected Q1 to have covered key points")
	}

	// Q2: too brief answer should receive 0 marks
	if res.Feedback[1].Score != 0 {
		t.Errorf("expected Q2 to receive 0 marks for brief answer, got %d", res.Feedback[1].Score)
	}

	// Q3: blank answer should receive 0 marks
	if res.Feedback[2].Score != 0 {
		t.Errorf("expected Q3 to receive 0 marks for blank answer, got %d", res.Feedback[2].Score)
	}

	// 3. Generate Mixed Quiz
	mixedQuiz, err := svc.GenerateQuiz(ctx, "user-mixed-1", dto.GenerateQuizRequest{
		Topic:         "Cellular Respiration",
		Difficulty:    "medium",
		TestType:      "mixed",
		QuestionCount: 4,
	})
	if err != nil {
		t.Fatalf("failed to generate mixed quiz: %v", err)
	}
	if mixedQuiz.TestType != "mixed" {
		t.Errorf("expected test_type 'mixed', got '%s'", mixedQuiz.TestType)
	}
	hasMCQ := false
	hasSubj := false
	for _, q := range mixedQuiz.Questions {
		if q.QuestionType == "mcq" {
			hasMCQ = true
		} else if q.QuestionType == "subjective" {
			hasSubj = true
		}
	}
	if !hasMCQ || !hasSubj {
		t.Errorf("expected mixed quiz to contain both MCQ and Subjective questions, got hasMCQ=%v hasSubj=%v", hasMCQ, hasSubj)
	}
}

func TestQuizService_EarlySubmissionAndUnansweredQuestions(t *testing.T) {
	ctx := context.Background()
	quizRepo := &mockQuizRepo{quizzes: make(map[string]*model.Quiz)}
	cogRepo := &mockCognitiveRepo{profiles: make(map[string]*model.CognitiveProfile)}
	svc := NewQuizService(quizRepo, cogRepo, nil)

	// 1. Generate a 5-question test
	quiz, err := svc.GenerateQuiz(ctx, "user-early-1", dto.GenerateQuizRequest{
		Topic:         "Quantum Mechanics",
		Difficulty:    "hard",
		QuestionCount: 5,
	})
	if err != nil {
		t.Fatalf("failed to generate quiz: %v", err)
	}

	if len(quiz.Questions) != 5 {
		t.Fatalf("expected 5 questions, got %d", len(quiz.Questions))
	}

	// 2. Student decides to submit early! Only answers question 0 correctly, and question 2 incorrectly.
	// Questions 1, 3, and 4 are completely omitted from the payload (or skipped).
	earlyAnswers := []dto.QuestionAnswerInput{
		{
			QuestionID:     quiz.Questions[0].ID,
			SelectedOption: quiz.Questions[0].CorrectOptionIndex, // Correct
		},
		{
			QuestionID:     quiz.Questions[2].ID,
			SelectedOption: (quiz.Questions[2].CorrectOptionIndex + 1) % 4, // Incorrect
		},
	}

	res, err := svc.SubmitQuiz(ctx, quiz.ID, "user-early-1", dto.SubmitQuizRequest{
		TimeTakenSeconds: 45, // Submitted very early in 45 seconds
		Answers:          earlyAnswers,
	})
	if err != nil {
		t.Fatalf("early submission failed: %v", err)
	}

	// Feedback MUST contain all 5 questions
	if len(res.Feedback) != 5 {
		t.Fatalf("expected 5 feedback items for early submit, got %d", len(res.Feedback))
	}

	// Q0 should be correct
	if !res.Feedback[0].IsCorrect || res.Feedback[0].Score != res.Feedback[0].MaxMarks {
		t.Errorf("expected Q0 to be correct, got isCorrect=%v score=%d", res.Feedback[0].IsCorrect, res.Feedback[0].Score)
	}

	// Q1 was skipped/omitted -> score 0, not attempted
	if res.Feedback[1].Score != 0 || res.Feedback[1].IsCorrect {
		t.Errorf("expected skipped Q1 to have score 0 and false, got score=%d isCorrect=%v", res.Feedback[1].Score, res.Feedback[1].IsCorrect)
	}
	if !strings.Contains(res.Feedback[1].Feedback, "not attempted") {
		t.Errorf("expected skipped Q1 feedback to mention 'not attempted', got %q", res.Feedback[1].Feedback)
	}

	// Q2 was wrong
	if res.Feedback[2].IsCorrect || res.Feedback[2].Score != 0 {
		t.Errorf("expected Q2 to be incorrect, got isCorrect=%v", res.Feedback[2].IsCorrect)
	}

	// Q3 and Q4 were skipped/omitted
	if res.Feedback[3].Score != 0 || res.Feedback[4].Score != 0 {
		t.Errorf("expected Q3 and Q4 to have score 0")
	}

	// Check Options are populated
	if len(res.Feedback[0].Options) == 0 {
		t.Errorf("expected Options to be populated in feedback")
	}
}

func TestQuizQuestionMarshalHidesAnswerKey(t *testing.T) {
	question := model.QuizQuestion{
		QuestionText:       "Which option is correct?",
		Options:            []string{"A", "B", "C", "D"},
		CorrectOptionIndex: 2,
		Explanation:        "The correct answer is C.",
		TrapWarning:        "Do not select A.",
		ModelAnswer:        "The full model answer.",
		Rubric:             []string{"Correct reasoning"},
	}

	data, err := json.Marshal(question)
	if err != nil {
		t.Fatalf("failed to marshal question: %v", err)
	}
	for _, privateField := range []string{
		"correct_option_index", "explanation", "trap_warning", "model_answer", "rubric",
	} {
		if strings.Contains(string(data), privateField) {
			t.Fatalf("quiz payload leaked %q: %s", privateField, data)
		}
	}
}

func TestQuizService_RejectsInvalidMCQFromAI(t *testing.T) {
	raw := `{"questions":[
		{"question_text":"Missing key","options":["A","B","C","D"],"explanation":"Explain"},
		{"question_text":"Out of range","options":["A","B","C","D"],"correct_option_index":4},
		{"question_text":"Too few options","options":["A","B"],"correct_option_index":0},
		{"question_text":"Valid answer text","options":["A","Correct","C","D"],"correct_answer":"Correct"}
	]}`

	questions := parseAIQuizQuestions(raw, "topic", "medium")
	if len(questions) != 1 {
		t.Fatalf("expected only the valid MCQ to be retained, got %d", len(questions))
	}
	if questions[0].CorrectOptionIndex != 1 {
		t.Fatalf("expected matching answer text to resolve to option 1, got %d", questions[0].CorrectOptionIndex)
	}
}

func TestQuizService_RespectsSupportedQuestionCount(t *testing.T) {
	svc := &quizService{}
	cases := []struct {
		requested int
		want      int
	}{
		{25, 25},
		{50, 50},
		{100, 50},
	}
	for _, tc := range cases {
		quiz, err := svc.GenerateQuiz(context.Background(), "guest-user", dto.GenerateQuizRequest{
			Topic: "Thermodynamics", Difficulty: "easy", QuestionCount: tc.requested,
		})
		if err != nil {
			t.Fatalf("failed to generate quiz for count %d: %v", tc.requested, err)
		}
		if len(quiz.Questions) != tc.want {
			t.Errorf("requested count %d: expected %d questions, got %d", tc.requested, tc.want, len(quiz.Questions))
		}
	}
}

func TestQuizService_EnforcesOwnershipAndAnswerIntegrity(t *testing.T) {
	svc := &quizService{quizRepo: nil}
	quiz := &model.Quiz{
		ID:     "owned-quiz",
		UserID: "owner",
		Questions: []*model.QuizQuestion{{
			ID: "question-1", QuestionType: "mcq",
			Options: []string{"A", "B", "C", "D"}, CorrectOptionIndex: 0,
			MaxMarks: 1,
		}},
	}
	svc.saveInMemoryQuiz(quiz)

	if _, err := svc.GetQuiz(context.Background(), quiz.ID, "other-user"); err == nil {
		t.Fatal("expected quiz retrieval by a different user to be rejected")
	}
	if _, err := svc.SubmitQuiz(context.Background(), quiz.ID, "other-user", dto.SubmitQuizRequest{
		Answers: []dto.QuestionAnswerInput{{QuestionID: "question-1", SelectedOption: 0}},
	}); err == nil {
		t.Fatal("expected submission by a different user to be rejected")
	}
	if err := svc.DeleteQuiz(context.Background(), quiz.ID, "other-user"); err == nil {
		t.Fatal("expected deletion by a different user to be rejected")
	}

	tests := []struct {
		name    string
		answers []dto.QuestionAnswerInput
	}{
		{
			name: "duplicate question",
			answers: []dto.QuestionAnswerInput{
				{QuestionID: "question-1", SelectedOption: 0},
				{QuestionID: "question-1", SelectedOption: 1},
			},
		},
		{
			name:    "unknown question",
			answers: []dto.QuestionAnswerInput{{QuestionID: "not-in-quiz", SelectedOption: 0}},
		},
		{
			name:    "out of range option",
			answers: []dto.QuestionAnswerInput{{QuestionID: "question-1", SelectedOption: 4}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := svc.SubmitQuiz(context.Background(), quiz.ID, "owner", dto.SubmitQuizRequest{Answers: tt.answers})
			if err == nil {
				t.Fatal("expected invalid submission to be rejected")
			}
		})
	}
}

func TestQuizService_ReturnsAttemptPersistenceErrors(t *testing.T) {
	repo := &mockQuizRepo{
		quizzes:        make(map[string]*model.Quiz),
		saveAttemptErr: errors.New("database unavailable"),
	}
	svc := NewQuizService(repo, &mockCognitiveRepo{profiles: make(map[string]*model.CognitiveProfile)}, nil)
	quiz, err := svc.GenerateQuiz(context.Background(), "user-1", dto.GenerateQuizRequest{
		Topic: "Thermodynamics", Difficulty: "easy", QuestionCount: 1,
	})
	if err != nil {
		t.Fatalf("failed to generate quiz: %v", err)
	}

	_, err = svc.SubmitQuiz(context.Background(), quiz.ID, "user-1", dto.SubmitQuizRequest{
		Answers: []dto.QuestionAnswerInput{{
			QuestionID: quiz.Questions[0].ID, SelectedOption: quiz.Questions[0].CorrectOptionIndex,
		}},
	})
	var persistenceErr *QuizAttemptPersistenceError
	if !errors.As(err, &persistenceErr) {
		t.Fatalf("expected explicit attempt persistence error, got %v", err)
	}
}

func TestQuizService_AIFailureDoesNotInjectFakeQuestions(t *testing.T) {
	orch := ai.NewOrchestrator([]string{}, []string{}, []string{})
	svc := NewQuizService(nil, nil, orch)

	_, err := svc.GenerateQuiz(context.Background(), "guest-user", dto.GenerateQuizRequest{
		Topic:         "DBMS",
		Difficulty:    "medium",
		QuestionCount: 5,
	})
	if err == nil {
		t.Fatal("expected error when AI orchestrator fails instead of injecting fake fallback questions")
	}
}
