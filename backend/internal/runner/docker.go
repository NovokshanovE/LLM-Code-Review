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

func (r *DockerRunner) Prepare(ctx context.Context, reviewID, repoURL, branch, baseBranch string) (Snapshot, error) {
	workDir := filepath.Join(r.root, reviewID)
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		return Snapshot{}, fmt.Errorf("create review workdir: %w", err)
	}

	script := strings.Join([]string{
		"set -eu",
		"rm -rf repo diff.patch tree.txt",
		"git clone --depth 100 --branch \"$BRANCH\" --single-branch \"$REPO_URL\" repo",
		"cd repo",
		"git fetch origin \"$BASE_BRANCH:refs/remotes/origin/$BASE_BRANCH\" --depth 100",
		"MERGE_BASE=$(git merge-base \"origin/$BASE_BRANCH\" HEAD || true)",
		"if [ -z \"$MERGE_BASE\" ]; then git fetch --unshallow origin || true; MERGE_BASE=$(git merge-base \"origin/$BASE_BRANCH\" HEAD); fi",
		"git diff --find-renames \"$MERGE_BASE..HEAD\" > /work/diff.patch",
		"git ls-files > /work/tree.txt",
	}, "\n")

	args := []string{
		"run", "--rm",
		"--entrypoint", "/bin/sh",
		"-e", "REPO_URL=" + repoURL,
		"-e", "BRANCH=" + branch,
		"-e", "BASE_BRANCH=" + baseBranch,
		"-v", workDir + ":/work",
		"-w", "/work",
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
		return Snapshot{}, fmt.Errorf("run repository container: %w: %s", err, string(output))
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
