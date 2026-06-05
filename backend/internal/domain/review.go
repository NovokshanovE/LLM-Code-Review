package domain

import "time"

type ReviewStatus string

const (
	ReviewStatusQueued       ReviewStatus = "queued"
	ReviewStatusRunning      ReviewStatus = "running"
	ReviewStatusCloning      ReviewStatus = "cloning"
	ReviewStatusFetchingBase ReviewStatus = "fetching_base"
	ReviewStatusDiffing      ReviewStatus = "diffing"
	ReviewStatusReviewing    ReviewStatus = "reviewing"
	ReviewStatusDone         ReviewStatus = "done"
	ReviewStatusFailed       ReviewStatus = "failed"
	ReviewStatusCancelled    ReviewStatus = "cancelled"
)

type UploadedFile struct {
	Name    string `bson:"name" json:"name"`
	Content string `bson:"content" json:"content"`
}

type ModelRef struct {
	ProviderID string `bson:"provider_id" json:"providerId"`
	ModelID    string `bson:"model_id" json:"modelId"`
	Label      string `bson:"label" json:"label"`
}

type Review struct {
	ID          string         `bson:"_id" json:"id"`
	RepoURL     string         `bson:"repo_url" json:"repoUrl"`
	Branch      string         `bson:"branch" json:"branch"`
	BaseBranch  string         `bson:"base_branch" json:"baseBranch"`
	Task        UploadedFile   `bson:"task" json:"task"`
	StyleFiles  []UploadedFile `bson:"style_files" json:"styleFiles"`
	Model       ModelRef       `bson:"model" json:"model"`
	Status      ReviewStatus   `bson:"status" json:"status"`
	RunnerLog   []string       `bson:"runner_log" json:"runnerLog"`
	ReportMD    string         `bson:"report_md" json:"reportMd"`
	Error       string         `bson:"error,omitempty" json:"error,omitempty"`
	LockedBy    string         `bson:"locked_by,omitempty" json:"lockedBy,omitempty"`
	LockedAt    *time.Time     `bson:"locked_at,omitempty" json:"lockedAt,omitempty"`
	Attempts    int            `bson:"attempts" json:"attempts"`
	CreatedAt   time.Time      `bson:"created_at" json:"createdAt"`
	UpdatedAt   time.Time      `bson:"updated_at" json:"updatedAt"`
	CompletedAt *time.Time     `bson:"completed_at,omitempty" json:"completedAt,omitempty"`
}
