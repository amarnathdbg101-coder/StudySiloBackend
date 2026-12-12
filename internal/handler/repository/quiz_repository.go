package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"goProjectStructure/internal/handler/model"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"
)

type QuizRepository interface {
	CreateQuizWithQuestions(ctx context.Context, quiz *model.Quiz, questions []*model.QuizQuestion) error
	AddQuestionsToQuiz(ctx context.Context, quizID string, questions []*model.QuizQuestion) error
	UpdateQuizTotalQuestions(ctx context.Context, quizID string, totalQuestions int) error
	GetQuizByID(ctx context.Context, id, userID string) (*model.Quiz, error)
	ListQuizzesByUser(ctx context.Context, userID string) ([]*model.Quiz, error)
	DeleteQuiz(ctx context.Context, id, userID string) error
	SaveAttempt(ctx context.Context, attempt *model.QuizAttempt) error
	ListAttemptsByUser(ctx context.Context, userID, quizID string) ([]*model.QuizAttempt, error)
}

type quizRepo struct {
	db     *pgxpool.Pool
	logger *zap.Logger
}

func NewQuizRepo(db *pgxpool.Pool, logger *zap.Logger) QuizRepository {
	return &quizRepo{db: db, logger: logger}
}

func marshalJSONListStr(v any) string {
	b, err := json.Marshal(v)
	if err != nil || len(b) == 0 || string(b) == "null" {
		return "[]"
	}
	return string(b)
}

func truncateStr(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen]
}

func (r *quizRepo) CreateQuizWithQuestions(ctx context.Context, quiz *model.Quiz, questions []*model.QuizQuestion) error {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	testType := truncateStr(quiz.TestType, 30)
	if testType == "" {
		testType = "mcq"
	}

	totalQ := quiz.TotalQuestions
	if totalQ <= 0 {
		totalQ = len(questions)
	}
	quizTitle := truncateStr(quiz.Title, 250)
	quizTopic := truncateStr(quiz.Topic, 200)
	quizDiff := truncateStr(quiz.Difficulty, 50)

	// 1. Insert Quiz with SAVEPOINT so legacy fallback never hits PostgreSQL 25P02 aborted transaction
	_, _ = tx.Exec(ctx, "SAVEPOINT sp_quiz")
	quizQuery := `
		INSERT INTO quizzes (user_id, course_id, note_id, title, topic, difficulty, test_type, total_questions, time_limit_minutes, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, NOW())
		RETURNING id, created_at
	`
	if err := tx.QueryRow(ctx, quizQuery,
		quiz.UserID, quiz.CourseID, quiz.NoteID,
		quizTitle, quizTopic, quizDiff, testType, totalQ, quiz.TimeLimitMinutes,
	).Scan(&quiz.ID, &quiz.CreatedAt); err != nil {
		_, _ = tx.Exec(ctx, "ROLLBACK TO SAVEPOINT sp_quiz")
		legacyQuizQuery := `
			INSERT INTO quizzes (user_id, course_id, note_id, title, topic, difficulty, total_questions, created_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, NOW())
			RETURNING id, created_at
		`
		if legacyErr := tx.QueryRow(ctx, legacyQuizQuery,
			quiz.UserID, quiz.CourseID, quiz.NoteID,
			quizTitle, quizTopic, quizDiff, totalQ,
		).Scan(&quiz.ID, &quiz.CreatedAt); legacyErr != nil {
			return fmt.Errorf("failed to insert quiz: %w (legacy fallback: %v)", err, legacyErr)
		}
	}
	_, _ = tx.Exec(ctx, "RELEASE SAVEPOINT sp_quiz")

	// 2. Insert Questions (Supporting both MCQ and Subjective with rubric, model answers, and source_url)
	qQuery := `
		INSERT INTO quiz_questions (quiz_id, question_type, question_text, options, correct_option_index, explanation, trap_warning, model_answer, rubric, max_marks, difficulty, topic, source_url, created_at)
		VALUES ($1, $2, $3, $4::jsonb, $5, $6, $7, $8, $9::jsonb, $10, $11, $12, $13, NOW())
		RETURNING id, created_at
	`
	for _, q := range questions {
		q.QuizID = quiz.ID
		q.QuestionType = truncateStr(q.QuestionType, 30)
		if q.QuestionType == "" {
			q.QuestionType = "mcq"
		}
		if q.MaxMarks <= 0 {
			if q.QuestionType == "subjective" {
				q.MaxMarks = 5
			} else {
				q.MaxMarks = 1
			}
		}
		qDiff := truncateStr(q.Difficulty, 50)
		qTopic := truncateStr(q.Topic, 150)
		optJSON := marshalJSONListStr(q.Options)
		rubricJSON := marshalJSONListStr(q.Rubric)

		_, _ = tx.Exec(ctx, "SAVEPOINT sp_question")
		if err := tx.QueryRow(ctx, qQuery,
			quiz.ID, q.QuestionType, q.QuestionText, optJSON, q.CorrectOptionIndex,
			q.Explanation, q.TrapWarning, q.ModelAnswer, rubricJSON, q.MaxMarks,
			qDiff, qTopic, q.SourceURL,
		).Scan(&q.ID, &q.CreatedAt); err != nil {
			_, _ = tx.Exec(ctx, "ROLLBACK TO SAVEPOINT sp_question")
			legacyQQuery := `
				INSERT INTO quiz_questions (quiz_id, question_text, options, correct_option_index, explanation, trap_warning, difficulty, topic, created_at)
				VALUES ($1, $2, $3::jsonb, $4, $5, $6, $7, $8, NOW())
				RETURNING id, created_at
			`
			if lErr := tx.QueryRow(ctx, legacyQQuery,
				quiz.ID, q.QuestionText, optJSON, q.CorrectOptionIndex,
				q.Explanation, q.TrapWarning, qDiff, qTopic,
			).Scan(&q.ID, &q.CreatedAt); lErr != nil {
				return fmt.Errorf("failed to insert question: %w (legacy fallback: %v)", err, lErr)
			}
		}
		_, _ = tx.Exec(ctx, "RELEASE SAVEPOINT sp_question")
	}

	if err := tx.Commit(ctx); err != nil {
		return err
	}

	quiz.Questions = questions
	return nil
}

// AddQuestionsToQuiz appends newly generated background-worker questions to an existing quiz.
func (r *quizRepo) AddQuestionsToQuiz(ctx context.Context, quizID string, questions []*model.QuizQuestion) error {
	if len(questions) == 0 {
		return nil
	}
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	qQuery := `
		INSERT INTO quiz_questions (quiz_id, question_type, question_text, options, correct_option_index, explanation, trap_warning, model_answer, rubric, max_marks, difficulty, topic, source_url, created_at)
		VALUES ($1, $2, $3, $4::jsonb, $5, $6, $7, $8, $9::jsonb, $10, $11, $12, $13, NOW())
		RETURNING id, created_at
	`
	for _, q := range questions {
		q.QuizID = quizID
		q.QuestionType = truncateStr(q.QuestionType, 30)
		if q.QuestionType == "" {
			q.QuestionType = "mcq"
		}
		if q.MaxMarks <= 0 {
			if q.QuestionType == "subjective" {
				q.MaxMarks = 5
			} else {
				q.MaxMarks = 1
			}
		}
		qDiff := truncateStr(q.Difficulty, 50)
		qTopic := truncateStr(q.Topic, 150)
		optJSON := marshalJSONListStr(q.Options)
		rubricJSON := marshalJSONListStr(q.Rubric)

		_, _ = tx.Exec(ctx, "SAVEPOINT sp_add_q")
		if err := tx.QueryRow(ctx, qQuery,
			quizID, q.QuestionType, q.QuestionText, optJSON, q.CorrectOptionIndex,
			q.Explanation, q.TrapWarning, q.ModelAnswer, rubricJSON, q.MaxMarks,
			qDiff, qTopic, q.SourceURL,
		).Scan(&q.ID, &q.CreatedAt); err != nil {
			_, _ = tx.Exec(ctx, "ROLLBACK TO SAVEPOINT sp_add_q")
			legacyQQuery := `
				INSERT INTO quiz_questions (quiz_id, question_text, options, correct_option_index, explanation, trap_warning, difficulty, topic, created_at)
				VALUES ($1, $2, $3::jsonb, $4, $5, $6, $7, $8, NOW())
				RETURNING id, created_at
			`
			if lErr := tx.QueryRow(ctx, legacyQQuery,
				quizID, q.QuestionText, optJSON, q.CorrectOptionIndex,
				q.Explanation, q.TrapWarning, qDiff, qTopic,
			).Scan(&q.ID, &q.CreatedAt); lErr != nil {
				return fmt.Errorf("failed to append question: %w (legacy fallback: %v)", err, lErr)
			}
		}
		_, _ = tx.Exec(ctx, "RELEASE SAVEPOINT sp_add_q")
	}

	return tx.Commit(ctx)
}

// UpdateQuizTotalQuestions updates total_questions if fewer AI questions were generated than requested.
func (r *quizRepo) UpdateQuizTotalQuestions(ctx context.Context, quizID string, totalQuestions int) error {
	if totalQuestions <= 0 {
		return nil
	}
	_, err := r.db.Exec(ctx, `UPDATE quizzes SET total_questions = $2 WHERE id = $1`, quizID, totalQuestions)
	return err
}

func (r *quizRepo) GetQuizByID(ctx context.Context, id, userID string) (*model.Quiz, error) {
	query := `
		SELECT id, user_id, course_id, note_id, title, topic, difficulty, COALESCE(test_type, 'mcq'), total_questions, COALESCE(time_limit_minutes, 0), created_at
		FROM quizzes
		WHERE id = $1 AND user_id = $2
	`
	q := &model.Quiz{}
	err := r.db.QueryRow(ctx, query, id, userID).Scan(
		&q.ID, &q.UserID, &q.CourseID, &q.NoteID,
		&q.Title, &q.Topic, &q.Difficulty, &q.TestType, &q.TotalQuestions, &q.TimeLimitMinutes,
		&q.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to query quiz: %w", err)
	}

	// Load questions with both MCQ and Subjective attributes
	qqQuery := `
		SELECT id, quiz_id, COALESCE(question_type, 'mcq'), question_text, options, correct_option_index, 
		       explanation, trap_warning, COALESCE(model_answer, ''), COALESCE(rubric, '[]'), COALESCE(max_marks, 1),
		       difficulty, topic, COALESCE(source_url, ''), created_at
		FROM quiz_questions
		WHERE quiz_id = $1
		ORDER BY created_at ASC
	`
	rows, err := r.db.Query(ctx, qqQuery, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	questions := []*model.QuizQuestion{}
	for rows.Next() {
		qq := &model.QuizQuestion{}
		var optJSON, rubricJSON []byte
		if err := rows.Scan(
			&qq.ID, &qq.QuizID, &qq.QuestionType, &qq.QuestionText, &optJSON,
			&qq.CorrectOptionIndex, &qq.Explanation, &qq.TrapWarning,
			&qq.ModelAnswer, &rubricJSON, &qq.MaxMarks,
			&qq.Difficulty, &qq.Topic, &qq.SourceURL, &qq.CreatedAt,
		); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(optJSON, &qq.Options)
		_ = json.Unmarshal(rubricJSON, &qq.Rubric)
		questions = append(questions, qq)
	}
	q.Questions = questions

	return q, nil
}

func (r *quizRepo) ListQuizzesByUser(ctx context.Context, userID string) ([]*model.Quiz, error) {
	query := `
		SELECT id, user_id, course_id, note_id, title, topic, difficulty, COALESCE(test_type, 'mcq'), total_questions, COALESCE(time_limit_minutes, 0), created_at
		FROM quizzes
		WHERE user_id = $1
		ORDER BY created_at DESC
	`
	rows, err := r.db.Query(ctx, query, userID)
	if err != nil {
		return nil, fmt.Errorf("failed to query quizzes: %w", err)
	}
	defer rows.Close()

	quizzes := []*model.Quiz{}
	quizIDs := make([]string, 0)
	quizByID := make(map[string]*model.Quiz)

	for rows.Next() {
		q := &model.Quiz{Questions: []*model.QuizQuestion{}}
		if err := rows.Scan(
			&q.ID, &q.UserID, &q.CourseID, &q.NoteID,
			&q.Title, &q.Topic, &q.Difficulty, &q.TestType, &q.TotalQuestions, &q.TimeLimitMinutes,
			&q.CreatedAt,
		); err != nil {
			return nil, err
		}
		quizzes = append(quizzes, q)
		quizIDs = append(quizIDs, q.ID)
		quizByID[q.ID] = q
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	if len(quizIDs) == 0 {
		return quizzes, nil
	}

	// Single batch query to attach all questions (eliminates N+1 query latency/timeouts)
	qqQuery := `
		SELECT id, quiz_id, COALESCE(question_type, 'mcq'), question_text, options, correct_option_index, 
		       explanation, trap_warning, COALESCE(model_answer, ''), COALESCE(rubric, '[]'), COALESCE(max_marks, 1),
		       difficulty, topic, COALESCE(source_url, ''), created_at
		FROM quiz_questions
		WHERE quiz_id = ANY($1::uuid[])
		ORDER BY created_at ASC
	`
	qRows, qErr := r.db.Query(ctx, qqQuery, quizIDs)
	if qErr == nil {
		defer qRows.Close()
		for qRows.Next() {
			qq := &model.QuizQuestion{}
			var optJSON, rubricJSON []byte
			if err := qRows.Scan(
				&qq.ID, &qq.QuizID, &qq.QuestionType, &qq.QuestionText, &optJSON,
				&qq.CorrectOptionIndex, &qq.Explanation, &qq.TrapWarning,
				&qq.ModelAnswer, &rubricJSON, &qq.MaxMarks,
				&qq.Difficulty, &qq.Topic, &qq.SourceURL, &qq.CreatedAt,
			); err == nil {
				_ = json.Unmarshal(optJSON, &qq.Options)
				_ = json.Unmarshal(rubricJSON, &qq.Rubric)
				if parent, ok := quizByID[qq.QuizID]; ok {
					parent.Questions = append(parent.Questions, qq)
				}
			}
		}
	}

	return quizzes, nil
}

func (r *quizRepo) SaveAttempt(ctx context.Context, attempt *model.QuizAttempt) error {
	answersJSON := marshalJSONListStr(attempt.Answers)
	query := `
		INSERT INTO quiz_attempts (quiz_id, user_id, score, total_score, percentage, answers, weak_areas_identified, time_taken_seconds, created_at)
		VALUES ($1, $2, $3, $4, $5, $6::jsonb, $7, $8, NOW())
		RETURNING id, created_at
	`
	return r.db.QueryRow(ctx, query,
		attempt.QuizID, attempt.UserID, attempt.Score, attempt.TotalScore,
		attempt.Percentage, answersJSON, attempt.WeakAreasIdentified,
		attempt.TimeTakenSeconds,
	).Scan(&attempt.ID, &attempt.CreatedAt)
}

func (r *quizRepo) ListAttemptsByUser(ctx context.Context, userID, quizID string) ([]*model.QuizAttempt, error) {
	query := `
		SELECT id, quiz_id, user_id, score, total_score, percentage, answers, weak_areas_identified, time_taken_seconds, created_at
		FROM quiz_attempts
		WHERE user_id = $1 AND ($2 = '' OR quiz_id = $2::uuid)
		ORDER BY created_at DESC
	`
	rows, err := r.db.Query(ctx, query, userID, quizID)
	if err != nil {
		return nil, fmt.Errorf("failed to query quiz attempts: %w", err)
	}
	defer rows.Close()

	attempts := []*model.QuizAttempt{}
	for rows.Next() {
		a := &model.QuizAttempt{}
		var answersJSON []byte
		if err := rows.Scan(
			&a.ID, &a.QuizID, &a.UserID, &a.Score, &a.TotalScore,
			&a.Percentage, &answersJSON, &a.WeakAreasIdentified,
			&a.TimeTakenSeconds, &a.CreatedAt,
		); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(answersJSON, &a.Answers)
		attempts = append(attempts, a)
	}
	return attempts, rows.Err()
}

// DeleteQuiz deletes a quiz and its cascading questions/attempts
func (r *quizRepo) DeleteQuiz(ctx context.Context, id, userID string) error {
	query := `DELETE FROM quizzes WHERE id = $1 AND user_id = $2`
	tag, err := r.db.Exec(ctx, query, id, userID)
	if err != nil {
		return fmt.Errorf("failed to delete quiz: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return errors.New("quiz not found or unauthorized")
	}
	return nil
}
