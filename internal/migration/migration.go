package migration

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/golang-migrate/migrate/v4"
	_ "github.com/golang-migrate/migrate/v4/database/postgres"
	_ "github.com/golang-migrate/migrate/v4/source/file"
	"github.com/jackc/pgx/v5/pgxpool"
)

// findMigrationPath dynamically locates the migration folder regardless of whether
// the binary is executed from project root, cmd/api, or as a systemd service.
func findMigrationPath() (string, error) {
	candidates := []string{
		"internal/migration",
		"../../internal/migration",
		"../internal/migration",
		"Backend/internal/migration",
	}

	for _, c := range candidates {
		checkFile := filepath.Join(c, "000001_create_users_table.up.sql")
		if info, err := os.Stat(checkFile); err == nil && !info.IsDir() {
			return filepath.ToSlash(c), nil
		}
	}
	return "", fmt.Errorf("migration directory not found across search paths: %v", candidates)
}

// RunAutoMigrations executes all pending migrations from the discovered migration folder.
func RunAutoMigrations(dbURL string) error {
	path, err := findMigrationPath()
	if err != nil {
		return fmt.Errorf("failed to locate migration path: %w", err)
	}

	m, err := migrate.New("file://"+path, dbURL)
	if err != nil {
		return fmt.Errorf("failed to create migration driver at %s: %w", path, err)
	}

	if err := m.Up(); err != nil && err != migrate.ErrNoChange {
		return fmt.Errorf("failed to run up migrations: %w", err)
	}

	return nil
}

// EnsureSchemaColumns runs fast idempotent ALTER statements to ensure critical columns/extensions exist
func EnsureSchemaColumns(pool *pgxpool.Pool) error {
	if pool == nil {
		return fmt.Errorf("database pool is required")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	queries := []string{
		"CREATE EXTENSION IF NOT EXISTS \"uuid-ossp\";",
		"CREATE EXTENSION IF NOT EXISTS \"pgcrypto\";",
		`ALTER TABLE users ADD COLUMN IF NOT EXISTS auth_provider VARCHAR(30) NOT NULL DEFAULT 'local';`,
		`ALTER TABLE users ADD COLUMN IF NOT EXISTS google_sub VARCHAR(255);`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_users_google_sub ON users(google_sub) WHERE google_sub IS NOT NULL AND google_sub <> '';`,
		`ALTER TABLE quiz_questions ADD COLUMN IF NOT EXISTS source_url TEXT NOT NULL DEFAULT '';`,
		`ALTER TABLE quizzes ADD COLUMN IF NOT EXISTS time_limit_minutes INT NOT NULL DEFAULT 0;`,
		`CREATE TABLE IF NOT EXISTS chat_sessions (
			id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
			user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			title VARCHAR(255) NOT NULL,
			created_at TIMESTAMP WITH TIME ZONE DEFAULT NOW(),
			updated_at TIMESTAMP WITH TIME ZONE DEFAULT NOW()
		);`,
		`CREATE INDEX IF NOT EXISTS idx_chat_sessions_user_updated ON chat_sessions(user_id, updated_at DESC);`,
		`ALTER TABLE chat_messages ADD COLUMN IF NOT EXISTS reference_images JSONB NOT NULL DEFAULT '[]'::jsonb;`,
		`CREATE TABLE IF NOT EXISTS ai_image_cache (
			query_hash VARCHAR(64) PRIMARY KEY,
			canonical_query TEXT NOT NULL,
			keywords TEXT[] NOT NULL DEFAULT '{}',
			images JSONB NOT NULL DEFAULT '[]'::jsonb,
			hit_count INT NOT NULL DEFAULT 1,
			last_used_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		);`,
		`CREATE INDEX IF NOT EXISTS idx_ai_image_cache_keywords_gin ON ai_image_cache USING GIN(keywords);`,
		`CREATE TABLE IF NOT EXISTS mind_maps (
			id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
			user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			title VARCHAR(255) NOT NULL,
			concept VARCHAR(255) NOT NULL,
			diagram_type VARCHAR(50) NOT NULL DEFAULT 'mindmap',
			domain_type VARCHAR(50) NOT NULL DEFAULT 'general',
			note_id UUID REFERENCES notes(id) ON DELETE SET NULL,
			data JSONB NOT NULL,
			is_pinned BOOLEAN NOT NULL DEFAULT FALSE,
			created_at TIMESTAMP WITH TIME ZONE DEFAULT NOW(),
			updated_at TIMESTAMP WITH TIME ZONE DEFAULT NOW()
		);`,
		`CREATE INDEX IF NOT EXISTS idx_mind_maps_user_updated ON mind_maps(user_id, updated_at DESC);`,
		`CREATE INDEX IF NOT EXISTS idx_mind_maps_user_concept ON mind_maps(user_id, concept);`,
		`CREATE INDEX IF NOT EXISTS idx_mind_maps_note ON mind_maps(note_id) WHERE note_id IS NOT NULL;`,
		`CREATE INDEX IF NOT EXISTS idx_mind_maps_data_gin ON mind_maps USING GIN(data);`,
		`ALTER TABLE cognitive_profiles ADD COLUMN IF NOT EXISTS ai_summary TEXT NOT NULL DEFAULT '';`,
		`ALTER TABLE cognitive_profiles ADD COLUMN IF NOT EXISTS custom_instructions TEXT NOT NULL DEFAULT '';`,
		`ALTER TABLE cognitive_profiles ADD COLUMN IF NOT EXISTS topic_mastery JSONB NOT NULL DEFAULT '{}';`,
		`ALTER TABLE cognitive_profiles ADD COLUMN IF NOT EXISTS readiness_score INT NOT NULL DEFAULT 50;`,
		`ALTER TABLE cognitive_profiles ADD COLUMN IF NOT EXISTS recommended_actions JSONB NOT NULL DEFAULT '[]';`,
		`ALTER TABLE cognitive_profiles ADD COLUMN IF NOT EXISTS total_doubts_asked INT NOT NULL DEFAULT 0;`,
		`CREATE INDEX IF NOT EXISTS idx_cognitive_profiles_readiness ON cognitive_profiles (user_id, readiness_score);`,
		`CREATE TABLE IF NOT EXISTS flashcard_decks (
			id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
			user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			title VARCHAR(255) NOT NULL,
			topic VARCHAR(255) NOT NULL,
			difficulty VARCHAR(50) NOT NULL DEFAULT 'medium',
			card_count INT NOT NULL DEFAULT 5,
			cards JSONB NOT NULL DEFAULT '[]',
			mastered_count INT NOT NULL DEFAULT 0,
			is_pinned BOOLEAN NOT NULL DEFAULT FALSE,
			created_at TIMESTAMP WITH TIME ZONE DEFAULT NOW(),
			updated_at TIMESTAMP WITH TIME ZONE DEFAULT NOW()
		);`,
		`CREATE INDEX IF NOT EXISTS idx_flashcard_decks_user_updated ON flashcard_decks(user_id, updated_at DESC);`,
		`CREATE INDEX IF NOT EXISTS idx_flashcard_decks_user_topic ON flashcard_decks(user_id, topic);`,
		`CREATE INDEX IF NOT EXISTS idx_flashcard_decks_cards_gin ON flashcard_decks USING GIN(cards);`,
		// AI Exam Study Roadmaps table - AI se generate hue roadmaps ko persist karne ke liye
		`CREATE TABLE IF NOT EXISTS ai_roadmaps (
			id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
			user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			exam_name VARCHAR(250) NOT NULL,
			overview TEXT NOT NULL DEFAULT '',
			syllabus_topics TEXT[] NOT NULL DEFAULT '{}',
			target_days INT NOT NULL DEFAULT 30,
			schedule JSONB NOT NULL DEFAULT '[]',
			is_active BOOLEAN NOT NULL DEFAULT TRUE,
			created_at TIMESTAMP WITH TIME ZONE DEFAULT NOW(),
			updated_at TIMESTAMP WITH TIME ZONE DEFAULT NOW()
		);`,
		`CREATE INDEX IF NOT EXISTS idx_ai_roadmaps_user_id ON ai_roadmaps(user_id);`,
		`CREATE INDEX IF NOT EXISTS idx_ai_roadmaps_user_active ON ai_roadmaps(user_id, is_active);`,
		`CREATE INDEX IF NOT EXISTS idx_ai_roadmaps_created ON ai_roadmaps(user_id, created_at DESC);`,
		`CREATE INDEX IF NOT EXISTS idx_ai_roadmaps_schedule_gin ON ai_roadmaps USING GIN(schedule);`,
		// AI Doubt Cache - 15ms instant responses for identical self-contained questions with 0 false positives
		`CREATE TABLE IF NOT EXISTS ai_doubt_cache (
			query_hash VARCHAR(64) PRIMARY KEY,
			question TEXT NOT NULL,
			mode VARCHAR(50) NOT NULL DEFAULT 'academic',
			language VARCHAR(50) NOT NULL DEFAULT 'auto',
			model VARCHAR(100) NOT NULL,
			active_provider VARCHAR(50) NOT NULL DEFAULT 'google',
			solution_markdown TEXT NOT NULL,
			spoken_transcript TEXT NOT NULL DEFAULT '',
			core_concept TEXT NOT NULL DEFAULT '',
			common_pitfalls TEXT NOT NULL DEFAULT '',
			follow_up_chips JSONB NOT NULL DEFAULT '[]'::jsonb,
			hit_count INT NOT NULL DEFAULT 1,
			created_at TIMESTAMP WITH TIME ZONE DEFAULT NOW(),
			updated_at TIMESTAMP WITH TIME ZONE DEFAULT NOW()
		);`,
		`CREATE INDEX IF NOT EXISTS idx_ai_doubt_cache_hash_lookup ON ai_doubt_cache(query_hash, mode, language);`,
		`CREATE INDEX IF NOT EXISTS idx_study_plans_user_completed ON study_plans(user_id, is_completed, due_date ASC);`,
		`CREATE INDEX IF NOT EXISTS idx_quizzes_user_created ON quizzes(user_id, created_at DESC);`,
		`CREATE INDEX IF NOT EXISTS idx_notes_user_folder ON notes(user_id, folder_id) WHERE folder_id IS NOT NULL;`,
		`CREATE INDEX IF NOT EXISTS idx_doubt_cache_hash_created ON ai_doubt_cache(query_hash, created_at DESC);`,
		// Simple Student To-Do, Subjects Syllabus & Weekly Routine
		`CREATE TABLE IF NOT EXISTS study_subjects (
			id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
			user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			name VARCHAR(150) NOT NULL,
			color_hex VARCHAR(16) NOT NULL DEFAULT '#2563EB',
			created_at TIMESTAMP WITH TIME ZONE DEFAULT NOW(),
			updated_at TIMESTAMP WITH TIME ZONE DEFAULT NOW()
		);`,
		`CREATE INDEX IF NOT EXISTS idx_study_subjects_user ON study_subjects(user_id, created_at ASC);`,
		`CREATE TABLE IF NOT EXISTS study_weekly_routine (
			id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
			user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			subject_id UUID REFERENCES study_subjects(id) ON DELETE SET NULL,
			subject_name VARCHAR(150) NOT NULL,
			weekday INT NOT NULL,
			start_time VARCHAR(16) NOT NULL DEFAULT '06:00',
			end_time VARCHAR(16) NOT NULL DEFAULT '07:00',
			notes VARCHAR(300) NOT NULL DEFAULT '',
			created_at TIMESTAMP WITH TIME ZONE DEFAULT NOW()
		);`,
		`CREATE INDEX IF NOT EXISTS idx_study_weekly_routine_user_day ON study_weekly_routine(user_id, weekday, start_time);`,
		`CREATE TABLE IF NOT EXISTS study_todo_tasks (
			id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
			user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			subject_id UUID REFERENCES study_subjects(id) ON DELETE SET NULL,
			subject_name VARCHAR(150) NOT NULL DEFAULT '',
			routine_id UUID REFERENCES study_weekly_routine(id) ON DELETE SET NULL,
			title VARCHAR(300) NOT NULL,
			due_date DATE,
			time_slot VARCHAR(16) NOT NULL DEFAULT '',
			is_my_day BOOLEAN NOT NULL DEFAULT FALSE,
			is_completed BOOLEAN NOT NULL DEFAULT FALSE,
			priority VARCHAR(16) NOT NULL DEFAULT 'medium',
			subtasks JSONB NOT NULL DEFAULT '[]',
			completed_at TIMESTAMP WITH TIME ZONE,
			created_at TIMESTAMP WITH TIME ZONE DEFAULT NOW(),
			updated_at TIMESTAMP WITH TIME ZONE DEFAULT NOW()
		);`,
		`CREATE INDEX IF NOT EXISTS idx_study_todo_tasks_user_day ON study_todo_tasks(user_id, is_my_day, due_date, is_completed);`,
		`CREATE INDEX IF NOT EXISTS idx_study_todo_tasks_subject ON study_todo_tasks(user_id, subject_id);`,
		// Exam Curricula - Server-side Syllabus & Smart Cognitive Prompts
		`CREATE TABLE IF NOT EXISTS exam_curricula (
			id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
			exam_code VARCHAR(50) UNIQUE NOT NULL,
			display_name VARCHAR(255) NOT NULL,
			keywords TEXT[] NOT NULL DEFAULT '{}',
			high_yield_topics TEXT[] NOT NULL DEFAULT '{}',
			common_traps TEXT[] NOT NULL DEFAULT '{}',
			created_at TIMESTAMP WITH TIME ZONE DEFAULT NOW(),
			updated_at TIMESTAMP WITH TIME ZONE DEFAULT NOW()
		);`,
		`CREATE INDEX IF NOT EXISTS idx_exam_curricula_code ON exam_curricula (exam_code);`,
		`INSERT INTO exam_curricula (exam_code, display_name, keywords, high_yield_topics, common_traps)
		VALUES
		(
			'gate_cs',
			'GATE Computer Science & IT',
			ARRAY['gate', 'computer', 'tech', 'code', 'coding', 'software', 'cs', 'it'],
			ARRAY['Data Structures & Algorithms', 'Operating Systems & Concurrency', 'Computer Networks & Protocols', 'Database Management & Indexing', 'Computer Architecture & Pipelining', 'Theory of Computation & Automata'],
			ARRAY['Deadlocks vs Starvation', 'B+ Tree Order vs Pointers', 'Pipelining Data Hazards', 'TCP Congestion Window Transitions']
		),
		(
			'neet_medical',
			'NEET Medical Entrance (UG)',
			ARRAY['neet', 'medical', 'biology', 'mbbs', 'doctor', 'usmle'],
			ARRAY['Molecular Basis of Inheritance', 'Human Physiology & Circulation', 'Genetics & Mendelian Principles', 'Organic Reaction Mechanisms', 'Chemical Equilibrium & Thermodynamics', 'Cell Structure & Division'],
			ARRAY['Mendelian Linkage Exceptions', 'Cardiac Cycle Pressure Timing', 'Le Chatelier Equilibrium Shifts', 'Enzyme Inhibition Kinetics']
		),
		(
			'jee_engineering',
			'JEE Main & Advanced (Engineering)',
			ARRAY['jee', 'iit', 'bitsat', 'engineering', 'physics', 'math'],
			ARRAY['Rotational Dynamics & Inertia', 'Electromagnetic Induction & Optics', 'Definite Integrals & Calculus', 'Thermodynamics & Heat Cycles', 'Matrices & Linear Transformations', 'Chemical Kinetics & Equilibrium'],
			ARRAY['Moment of Inertia Parallel Axis Sign', 'Lenz Law Induced EMF Signs', 'Definite Integral Discontinuity Traps', 'Carnot Efficiency Limits']
		),
		(
			'cbse_school',
			'CBSE / ICSE School Boards (Class 10 & 12)',
			ARRAY['class 10', 'class 12', 'cbse', 'icse', 'board', 'school'],
			ARRAY['Electricity & Ohm''s Law', 'Light: Reflection & Refraction', 'Carbon & Its Chemical Compounds', 'Life Processes & Circulation', 'Quadratic Equations & Trigonometry', 'Acids, Bases & Salts'],
			ARRAY['Series vs Parallel Resistance Power Dissipation', 'Lens Formula Sign Convention', 'Homologous Series Functional Groups', 'pH Scale Logarithmic Shifts']
		),
		(
			'upsc_civil',
			'UPSC Civil Services Examination',
			ARRAY['upsc', 'civil', 'ias', 'ips', 'humanities', 'history', 'polity'],
			ARRAY['Indian Constitutional Framework & Rights', 'Monsoon Dynamics & Physical Geography', 'Macroeconomics, Inflation & Monetary Policy', 'Modern Indian Freedom Movement', 'International Relations & Multilateral Treaties', 'Environmental Ecology & Biodiversity'],
			ARRAY['Fundamental Rights vs DPSP Precedence', 'El Nino vs Indian Ocean Dipole Patterns', 'Repo Rate vs Reverse Repo Impact on Money Supply', 'Ramsar Wetland Classification']
		),
		(
			'general',
			'General Academic Studies',
			ARRAY['general', 'academic', 'studies', 'college', 'foundation'],
			ARRAY['Active Recall & Spaced Repetition', 'Critical Thinking & Logic Proofs', 'Scientific Method & Data Analysis', 'Core Mathematical Foundations', 'Thermodynamics Principles', 'Probability & Applied Statistics'],
			ARRAY['Correlation vs Causation', 'Bayes Theorem Prior Probability Fallacy', 'Entropy Increase in Closed Systems']
		)
		ON CONFLICT (exam_code) DO NOTHING;`,
		// Subjective Exam Questions & Rubric Grading
		`ALTER TABLE quiz_questions ADD COLUMN IF NOT EXISTS question_type VARCHAR(30) NOT NULL DEFAULT 'mcq';`,
		`ALTER TABLE quiz_questions ADD COLUMN IF NOT EXISTS model_answer TEXT NOT NULL DEFAULT '';`,
		`ALTER TABLE quiz_questions ADD COLUMN IF NOT EXISTS rubric JSONB NOT NULL DEFAULT '[]'::jsonb;`,
		`ALTER TABLE quiz_questions ADD COLUMN IF NOT EXISTS max_marks INT NOT NULL DEFAULT 1;`,
		`ALTER TABLE quizzes ADD COLUMN IF NOT EXISTS test_type VARCHAR(30) NOT NULL DEFAULT 'mcq';`,
		`CREATE INDEX IF NOT EXISTS idx_quiz_questions_type ON quiz_questions (quiz_id, question_type);`,
	}

	for index, q := range queries {
		if _, err := pool.Exec(ctx, q); err != nil {
			return fmt.Errorf("ensure schema statement %d: %w", index+1, err)
		}
	}
	return nil
}
