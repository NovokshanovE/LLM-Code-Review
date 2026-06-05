package runner

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

type Snapshot struct {
	WorkDir string
	Diff    string
	Tree    string
}

type Stage string

const (
	StageCloning      Stage = "cloning"
	StageFetchingBase Stage = "fetching_base"
	StageDiffing      Stage = "diffing"
)

type DockerRunner struct {
	image     string
	root      string
	network   string
	certsPath string
	sshPath   string
	sslVerify bool
}

func NewDockerRunner(image, root, network, certsPath, sshPath string, sslVerify bool) *DockerRunner {
	return &DockerRunner{image: image, root: root, network: network, certsPath: certsPath, sshPath: sshPath, sslVerify: sslVerify}
}

func (r *DockerRunner) Prepare(ctx context.Context, reviewID, repoURL, branch, baseBranch string, onStage func(Stage) error) (Snapshot, error) {
	workDir := filepath.Join(r.root, reviewID)
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		return Snapshot{}, fmt.Errorf("create review workdir: %w", err)
	}

	if err := cleanWorkDir(workDir); err != nil {
		return Snapshot{}, err
	}

	env := map[string]string{
		"REPO_URL":    repoURL,
		"BRANCH":      branch,
		"BASE_BRANCH": baseBranch,
	}

	if err := notifyStage(onStage, StageCloning); err != nil {
		return Snapshot{}, err
	}
	if err := r.runContainer(ctx, workDir, env, "set -eu\ngit clone --depth 100 --branch \"$BRANCH\" --single-branch \"$REPO_URL\" repo"); err != nil {
		return Snapshot{}, fmt.Errorf("clone repository: %w", err)
	}

	if err := notifyStage(onStage, StageFetchingBase); err != nil {
		return Snapshot{}, err
	}
	if err := r.runContainer(ctx, workDir, env, "set -eu\ncd repo\ngit fetch origin \"$BASE_BRANCH:refs/remotes/origin/$BASE_BRANCH\" --depth 100"); err != nil {
		return Snapshot{}, fmt.Errorf("fetch base branch: %w", err)
	}

	if err := notifyStage(onStage, StageDiffing); err != nil {
		return Snapshot{}, err
	}
	diffScript := strings.Join([]string{
		"set -eu",
		"cd repo",
		"MERGE_BASE=$(git merge-base \"origin/$BASE_BRANCH\" HEAD || true)",
		"if [ -z \"$MERGE_BASE\" ]; then git fetch --unshallow origin || true; MERGE_BASE=$(git merge-base \"origin/$BASE_BRANCH\" HEAD); fi",
		"git diff --find-renames \"$MERGE_BASE..HEAD\" > /work/diff.patch",
		"git ls-files > /work/tree.txt",
	}, "\n")
	if err := r.runContainer(ctx, workDir, env, diffScript); err != nil {
		return Snapshot{}, fmt.Errorf("create branch diff: %w", err)
	}

	diff, err := os.ReadFile(filepath.Join(workDir, "diff.patch"))
	if err != nil {
		return Snapshot{}, fmt.Errorf("read diff: %w", err)
	}
	tree, err := os.ReadFile(filepath.Join(workDir, "tree.txt"))
	if err != nil {
		return Snapshot{}, fmt.Errorf("read tree: %w", err)
	}

	return Snapshot{WorkDir: workDir, Diff: string(diff), Tree: string(tree)}, nil
}

func notifyStage(onStage func(Stage) error, stage Stage) error {
	if onStage == nil {
		return nil
	}
	if err := onStage(stage); err != nil {
		return fmt.Errorf("mark runner stage %s: %w", stage, err)
	}
	return nil
}

func cleanWorkDir(workDir string) error {
	paths := []string{
		filepath.Join(workDir, "repo"),
		filepath.Join(workDir, "diff.patch"),
		filepath.Join(workDir, "tree.txt"),
	}
	for _, path := range paths {
		if err := os.RemoveAll(path); err != nil {
			return fmt.Errorf("clean review workdir: %w", err)
		}
	}
	return nil
}

func (r *DockerRunner) runContainer(ctx context.Context, workDir string, env map[string]string, script string) error {
	args := []string{
		"run", "--rm",
		"--entrypoint", "/bin/sh",
		"-v", workDir + ":/work",
		"-w", "/work",
	}
	for key, value := range env {
		args = append(args, "-e", key+"="+value)
	}
	if !r.sslVerify {
		args = append(args, "-e", "GIT_SSL_NO_VERIFY=true")
	}
	if r.certsPath != "" {
		args = append(args, "-v", r.certsPath+":/etc/ssl/certs:ro")
	}
	if r.sshPath != "" {
		args = append(args,
			"-v", r.sshPath+":/root/.ssh:ro",
			"-e", "GIT_SSH_COMMAND=ssh -o StrictHostKeyChecking=no",
		)
	}
	args = append(args, r.image, "-c", script)
	if r.network != "" {
		args = append([]string{"run", "--rm", "--network", r.network}, args[2:]...)
	}

	cmd := exec.CommandContext(ctx, "docker", args...)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("run repository container: %w: %s", err, string(output))
	}
	return nil
}
