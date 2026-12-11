# 🚀 StudySilo Backend — Ultra-Fast, Scalable AI Study Platform

A production-grade, high-performance Go backend powering the **StudySilo AI Study Platform**. Designed for sub-millisecond response times, low latency, high concurrency, and multi-modal personal AI learning capabilities.

---

## ⚡ Key Highlights & Core Features

### 1. 🏎️ Ultra-Fast High-Concurrency Architecture
- **64-Bucket Sharded Rate Limiter**: 98% reduced lock contention under heavy concurrent bursts.
- **Sub-Millisecond RAM Caching**: `<0.1ms` profile response times via thread-safe in-memory cache.
- **Outbound AI Connection Pooling**: Persistent HTTP/2 & Keep-Alive connections to Google Gemini & OpenAI (150ms-300ms TLS handshake latency eliminated).
- **HTTP Response Compression**: Integrated Gzip compression (`chimiddleware.Compress(5)`) reducing payload transfer sizes by 60%-80%.
- **Zero-Allocation Zap HTTP Logger**: Ultra-fast structured logging.
- **Tuned PostgreSQL Pool & Performance Indexes**: `pgxpool` tuned with 50 max connections & composite SQL indexes.

### 2. 🛡️ Enterprise Production Security & Reliability
- **Idempotency Key Middleware (`X-Idempotency-Key`)**: Prevents duplicate AI model calls and duplicate DB insertions on network retries or double-taps.
- **JWT Token Revocation & Secure Logout (`POST /api/v1/auth/logout`)**: Instant token blacklisting in memory.
- **Real-Time System Telemetry (`GET /health/metrics`)**: Exposes live goroutine counts, allocated RAM, heap stats, and DB pool connection statistics.
- **Background Maintenance Worker**: Periodic connection pool health checks and RAM cache optimization.

### 3. 🧠 1-on-1 Personal AI Study Companion
- **Dynamic Pattern Adaptation**: AI response structure adapts dynamically to user intent without forcing rigid templates.
- **Persistent Cognitive Memory**: Automatically injects student's `TargetExam`, `AcademicLevel`, `WeakTopics`, and `ExamTraps` into every doubt solution.
- **7 Specialized Assistant Personas**:
  - `feynman`: Feynman Analogies & Mental Models.
  - `pyqstrategist`: 15-year Previous Year Question Marks Maximizer & Scoring Keywords.
  - `socratic`: Step-by-Step Guided Discovery Coach.
  - `traphunter`: Exam Trap & Error Forensics Hunter.
  - `derivation`: Step-by-Step LaTeX Mathematical Proof Engine.
  - `studyplanner`: Spaced Repetition Revision Roadmap (1d, 3d, 7d, 21d).
  - `cheatsheet`: High-Yield Formula Cheat Sheet & Active Recall Flashcard Set.
- **Multi-Modal AI Capabilities**: Spoken Voice Doubt Solving + Handwritten Note Vision Analysis + Interactive Node-Edge Mindmaps (`/api/v1/ai/diagram`).
- **SuperMemo SM-2 Spaced Repetition Engine (`POST /api/v1/ai/flashcards/review`)**: Calculates optimal revision intervals ($I_n$) and Ease Factors ($EF$) for maximum long-term memory retention.

---

## 📖 Endpoints & API Reference

Server default address: `http://localhost:8080`

- **Interactive Swagger Documentation**: `http://localhost:8080/swagger/index.html`
- **Health Check Probes**:
  - `GET /health` (Overall health)
  - `GET /health/live` (Kubernetes Liveness Probe)
  - `GET /health/ready` (Kubernetes Readiness Probe)
  - `GET /health/metrics` (System & DB Telemetry)
- **Authentication**:
  - `POST /api/v1/auth/register` (Account Registration)
  - `POST /api/v1/auth/login` (Authentication)
  - `POST /api/v1/auth/logout` (JWT Token Revocation)
  - `GET /api/v1/auth/profile` (Protected User Profile)
- **AI Learning & Doubt Resolution**:
  - `POST /api/v1/ai/doubt` (Step-by-step doubt resolution)
  - `POST /api/v1/ai/doubt/stream` (Real-time SSE token streaming)
  - `POST /api/v1/ai/diagram` (Mindmap & Flowchart generator)
  - `POST /api/v1/ai/flashcards/review` (Anki/SuperMemo SM-2 Spaced Repetition calculator)
  - `GET /api/v1/ai/sessions` (List conversation threads)
  - `POST /api/v1/ai/sessions` (Create conversation thread)
  - `GET /api/v1/ai/sessions/{id}` (Get conversation turns)
  - `POST /api/v1/ai/analyze-notes` (Note summarization & flashcard extraction)
- **Adaptive AI Quizzes**:
  - `GET /api/v1/quizzes` (List student quizzes)
  - `POST /api/v1/quizzes/generate` (Generate adaptive quiz on weak topics)
  - `GET /api/v1/quizzes/{id}` (Get quiz with questions)
  - `POST /api/v1/quizzes/{id}/submit` (Evaluate answers & update cognitive profile)
  - Answer keys, explanations, and grading rubrics are returned only after submission.
- **Student Cognitive Profile**:
  - `GET /api/v1/profile/cognitive` (Fetch cognitive memory profile)
  - `PUT /api/v1/profile/cognitive` (Update target exam & weak topics)

---

## ⚡ Quick Start

### 1. Configure Environment (`.env`)
```ini
PORT=8080
ENV=development
DATABASE_URL=postgres://postgres:password@localhost:5432/studysilo?sslmode=disable
JWT_SECRET=a-long-random-secret-key-at-least-32-characters
GEMINI_API_KEYS=your-gemini-key-1,your-gemini-key-2
OPENAI_API_KEYS=your-openai-key-1
```

### 2. Run Database Migrations
```bash
go run ./cmd/migrate up
```

### 3. Run Application Server
```bash
.\run-backend.bat
# Or: go run ./cmd/api
```

### 4. Run Unit Tests
```bash
go test ./...
```

---

## 🏗️ Project Architecture

```text
├── bin/                        # Compiled executable binaries
├── cmd/
│   ├── api/                    # HTTP server entrypoint
│   ├── migrate/                # SQL Migration CLI tool
│   └── seed/                   # Database seeder
├── docs/                       # Swagger OpenAPI documentation
├── internal/
│   ├── handler/
│   │   ├── controller/         # HTTP handlers & JSON binding
│   │   ├── dto/                # Request & Response structs with validation
│   │   ├── model/              # Database entities
│   │   ├── repository/         # SQL queries using pgxpool
│   │   ├── routes/             # Chi router & endpoint grouping
│   │   └── services/           # Domain business logic & AI orchestration
│   ├── middleware/             # Sharded Rate Limiter, Zap Logger, CORS, Idempotency, Auth
│   ├── migration/              # SQL Migration files (.up.sql / .down.sql)
│   ├── reuse/                  # SM-2 Spaced Repetition, Memory Cache, JWT, Errors, Pagination
│   ├── servers/                # Production HTTP server with graceful shutdown
│   ├── utils/                  # DB pool configuration & loader
│   └── worker/                 # Scheduled background maintenance workers
└── scripts/                    # Automation scripts
```
