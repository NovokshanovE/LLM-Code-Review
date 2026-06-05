package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"os"
	"strings"
	"time"

	"review-platform/backend/internal/agent"
	"review-platform/backend/internal/config"
	"review-platform/backend/internal/domain"
	"review-platform/backend/internal/runner"
	"review-platform/backend/internal/storage"
)

const (
	workerPollInterval = 2 * time.Second
	workerLockTimeout  = 10 * time.Minute
	workerHeartbeat    = 30 * time.Second
	reviewTimeout      = 30 * time.Minute
)

type Server struct {
	cfg    config.Config
	store  *storage.MongoStore
	runner *runner.DockerRunner
	agent  *agent.OpenAICompatibleAgent
	logger *slog.Logger
}

func NewServer(cfg config.Config, store *storage.MongoStore, runner *runner.DockerRunner, agent *agent.OpenAICompatibleAgent, logger *slog.Logger) *Server {
	return &Server{cfg: cfg, store: store, runner: runner, agent: agent, logger: logger}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/models", s.handleModels)
	mux.HandleFunc("GET /api/reviews", s.handleListReviews)
	mux.HandleFunc("POST /api/reviews", s.handleCreateReview)
	mux.HandleFunc("GET /api/reviews/{id}", s.handleGetReview)
	return withCORS(mux)
}

func (s *Server) handleModels(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.cfg.Models)
}

func (s *Server) handleListReviews(w http.ResponseWriter, r *http.Request) {
	reviews, err := s.store.ListReviews(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, reviews)
}

func (s *Server) handleGetReview(w http.ResponseWriter, r *http.Request) {
	review, err := s.store.GetReview(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	writeJSON(w, http.StatusOK, review)
}

func (s *Server) handleCreateReview(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("parse multipart form: %w", err))
		return
	}

	repoURL := strings.TrimSpace(r.FormValue("repoUrl"))
	branch := strings.TrimSpace(r.FormValue("branch"))
	baseBranch := strings.TrimSpace(r.FormValue("baseBranch"))
	providerID := strings.TrimSpace(r.FormValue("providerId"))
	modelID := strings.TrimSpace(r.FormValue("modelId"))
	repoURL = normalizeRepoURL(repoURL)
	if repoURL == "" || branch == "" || providerID == "" || modelID == "" {
		writeError(w, http.StatusBadRequest, fmt.Errorf("repoUrl, branch, providerId and modelId are required"))
		return
	}
	if baseBranch == "" {
		baseBranch = "main"
	}

	task, err := readTaskInput(r.MultipartForm.File["task"], r.FormValue("taskText"))
	if err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("read task: %w", err))
		return
	}
	styleFiles, err := readStyleInputs(r.MultipartForm.File["styleFiles"], r.FormValue("styleText"))
	if err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("read style files: %w", err))
		return
	}
	model, ok := s.cfg.FindModel(providerID, modelID)
	if !ok {
		writeError(w, http.StatusBadRequest, fmt.Errorf("unknown model %s/%s", providerID, modelID))
		return
	}

	now := time.Now().UTC()
	review := domain.Review{
		ID:         fmt.Sprintf("%d", now.UnixNano()),
		RepoURL:    repoURL,
		Branch:     branch,
		BaseBranch: baseBranch,
		Task:       task,
		StyleFiles: styleFiles,
		Model: domain.ModelRef{
			ProviderID: model.ProviderID,
			ModelID:    model.ModelID,
			Label:      model.Label,
		},
		Status:    domain.ReviewStatusQueued,
		RunnerLog: []string{"Review job enqueued. Waiting for worker."},
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := s.store.CreateReview(r.Context(), review); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	writeJSON(w, http.StatusAccepted, review)
}

func (s *Server) StartWorkers(ctx context.Context, count int) {
	if count < 1 {
		count = 1
	}
	for index := range count {
		workerID := fmt.Sprintf("%s-%d-%d", hostname(), os.Getpid(), index+1)
		go s.workerLoop(ctx, workerID)
	}
}

func (s *Server) workerLoop(ctx context.Context, workerID string) {
	ticker := time.NewTicker(workerPollInterval)
	defer ticker.Stop()

	for {
		if s.claimAndRun(ctx, workerID) {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Server) claimAndRun(ctx context.Context, workerID string) bool {
	review, err := s.store.ClaimNextReview(ctx, workerID, time.Now().UTC().Add(-workerLockTimeout))
	if errors.Is(err, storage.ErrNoQueuedReview) {
		return false
	}
	if err != nil {
		s.logger.Error("claim review job", "worker", workerID, "error", err)
		return false
	}

	model, ok := s.cfg.FindModel(review.Model.ProviderID, review.Model.ModelID)
	if !ok {
		message := fmt.Sprintf("unknown model %s/%s", review.Model.ProviderID, review.Model.ModelID)
		s.logger.Error("review model not found", "worker", workerID, "id", review.ID, "model", message)
		if err := s.store.MarkFailed(ctx, review.ID, message); err != nil {
			s.logger.Error("mark review failed", "worker", workerID, "id", review.ID, "error", err)
		}
		return true
	}

	if err := s.store.AppendRunnerLog(ctx, review.ID, fmt.Sprintf("Worker %s claimed review job.", workerID)); err != nil {
		s.logger.Error("append runner log", "worker", workerID, "id", review.ID, "error", err)
		return true
	}
	s.runReview(ctx, workerID, review.ID, model)
	return true
}

func hostname() string {
	name, err := os.Hostname()
	if err != nil || name == "" {
		return "review-worker"
	}
	return name
}

func (s *Server) runReview(parent context.Context, workerID, id string, model config.Model) {
	ctx, cancel := context.WithTimeout(parent, reviewTimeout)
	defer cancel()
	stopHeartbeat := s.startLockHeartbeat(ctx, workerID, id)
	defer stopHeartbeat()

	review, err := s.store.GetReview(ctx, id)
	if err != nil {
		s.logger.Error("load review", "id", id, "error", err)
		return
	}
	if err := s.store.AppendRunnerLog(ctx, id, "Review job started."); err != nil {
		s.logger.Error("append runner log", "id", id, "error", err)
		return
	}
	snapshot, err := s.runner.Prepare(ctx, id, review.RepoURL, review.Branch, review.BaseBranch, func(stage runner.Stage) error {
		return s.store.MarkStatus(ctx, id, reviewStatusFromRunnerStage(stage))
	}, func(entry string) error {
		return s.store.AppendRunnerLog(ctx, id, entry)
	})
	if err != nil {
		if ctx.Err() != nil {
			s.logger.Info("review interrupted", "id", id, "error", ctx.Err())
			return
		}
		s.markFailed(ctx, id, err)
		return
	}
	if err := s.store.MarkStatus(ctx, id, domain.ReviewStatusReviewing); err != nil {
		s.logger.Error("mark review reviewing", "id", id, "error", err)
		return
	}
	if err := s.store.AppendRunnerLog(ctx, id, "== reviewing ==\nSending diff and requirements to the selected model."); err != nil {
		s.logger.Error("append runner log", "id", id, "error", err)
		return
	}
	report, err := s.agent.Review(ctx, model, review, snapshot)
	if err != nil {
		if ctx.Err() != nil {
			s.logger.Info("review interrupted", "id", id, "error", ctx.Err())
			return
		}
		s.markFailed(ctx, id, err)
		return
	}
	if err := s.store.AppendRunnerLog(ctx, id, "LLM review completed."); err != nil {
		s.logger.Error("append runner log", "id", id, "error", err)
		return
	}
	if err := s.store.MarkDone(ctx, id, report); err != nil {
		s.logger.Error("mark review done", "id", id, "error", err)
	}
}

func (s *Server) startLockHeartbeat(ctx context.Context, workerID, id string) func() {
	done := make(chan struct{})
	go func() {
		ticker := time.NewTicker(workerHeartbeat)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-done:
				return
			case <-ticker.C:
				if err := s.store.RefreshLock(ctx, id, workerID); err != nil {
					s.logger.Error("refresh review lock", "worker", workerID, "id", id, "error", err)
				}
			}
		}
	}()
	return func() { close(done) }
}

func reviewStatusFromRunnerStage(stage runner.Stage) domain.ReviewStatus {
	switch stage {
	case runner.StageCloning:
		return domain.ReviewStatusCloning
	case runner.StageFetchingBase:
		return domain.ReviewStatusFetchingBase
	case runner.StageDiffing:
		return domain.ReviewStatusDiffing
	default:
		return domain.ReviewStatusRunning
	}
}

func (s *Server) markFailed(ctx context.Context, id string, err error) {
	s.logger.Error("review failed", "id", id, "error", err)
	if logErr := s.store.AppendRunnerLog(ctx, id, "ERROR: "+err.Error()); logErr != nil {
		s.logger.Error("append runner failure log", "id", id, "error", logErr)
	}
	if markErr := s.store.MarkFailed(ctx, id, err.Error()); markErr != nil {
		s.logger.Error("mark review failed", "id", id, "error", markErr)
	}
}

func normalizeRepoURL(repoURL string) string {
	if repoURL == "" {
		return ""
	}
	if strings.Contains(repoURL, "://") {
		return repoURL
	}
	if strings.Contains(repoURL, "@") {
		return repoURL
	}
	if strings.Contains(repoURL, ":") && !strings.Contains(repoURL, "/") {
		return repoURL
	}
	return "https://" + repoURL
}

func readTaskInput(headers []*multipart.FileHeader, manualText string) (domain.UploadedFile, error) {
	files, err := readMarkdownFiles(headers)
	if err != nil {
		return domain.UploadedFile{}, err
	}
	manualText = strings.TrimSpace(manualText)
	if len(files) == 0 && manualText == "" {
		return domain.UploadedFile{}, fmt.Errorf("task markdown file or manual task text is required")
	}
	if len(files) > 1 {
		return domain.UploadedFile{}, fmt.Errorf("only one task markdown file is allowed")
	}
	if len(files) == 0 {
		return domain.UploadedFile{Name: "manual-task.md", Content: manualText}, nil
	}
	if manualText == "" {
		return files[0], nil
	}
	return domain.UploadedFile{
		Name:    files[0].Name + " + manual-task.md",
		Content: files[0].Content + "\n\n# Manual task description\n\n" + manualText,
	}, nil
}

func readStyleInputs(headers []*multipart.FileHeader, manualText string) ([]domain.UploadedFile, error) {
	files, err := readMarkdownFiles(headers)
	if err != nil {
		return nil, err
	}
	manualText = strings.TrimSpace(manualText)
	if manualText != "" {
		files = append(files, domain.UploadedFile{Name: "manual-style.md", Content: manualText})
	}
	return files, nil
}

func readMarkdownFiles(headers []*multipart.FileHeader) ([]domain.UploadedFile, error) {
	files := make([]domain.UploadedFile, 0, len(headers))
	for _, header := range headers {
		if header == nil {
			continue
		}
		if !strings.HasSuffix(strings.ToLower(header.Filename), ".md") {
			return nil, fmt.Errorf("%s is not a markdown file", header.Filename)
		}
		file, err := header.Open()
		if err != nil {
			return nil, fmt.Errorf("open %s: %w", header.Filename, err)
		}
		raw, readErr := io.ReadAll(io.LimitReader(file, 2<<20))
		closeErr := file.Close()
		if readErr != nil {
			return nil, fmt.Errorf("read %s: %w", header.Filename, readErr)
		}
		if closeErr != nil {
			return nil, fmt.Errorf("close %s: %w", header.Filename, closeErr)
		}
		files = append(files, domain.UploadedFile{Name: header.Filename, Content: string(raw)})
	}
	return files, nil
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		slog.Error("write json response", "error", err)
	}
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

func withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		w.Header().Set("Access-Control-Allow-Methods", "GET,POST,OPTIONS")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}
