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
	user      string
	sslVerify bool
}

func NewDockerRunner(image, root, network, certsPath, sshPath, user string, sslVerify bool) *DockerRunner {
	return &DockerRunner{image: image, root: root, network: network, certsPath: certsPath, sshPath: sshPath, user: user, sslVerify: sslVerify}
}

func (r *DockerRunner) Prepare(ctx context.Context, reviewID, repoURL, branch, baseBranch string, onStage func(Stage) error, onLog func(string) error) (Snapshot, error) {
	workDir := filepath.Join(r.root, reviewID)
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		return Snapshot{}, fmt.Errorf("create review workdir: %w", err)
	}
	if err := os.Chmod(workDir, 0o777); err != nil {
		return Snapshot{}, fmt.Errorf("allow runner workdir writes: %w", err)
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
	if err := notifyLog(onLog, "== cloning ==\nCloning review branch."); err != nil {
		return Snapshot{}, err
	}
	output, err := r.runContainer(ctx, workDir, env, "set -eu\ngit clone --depth 100 --branch \"$BRANCH\" --single-branch \"$REPO_URL\" repo")
	if err != nil {
		return Snapshot{}, fmt.Errorf("clone repository: %w", err)
	}
	if err := notifyCommandOutput(onLog, output); err != nil {
		return Snapshot{}, err
	}

	if err := notifyStage(onStage, StageFetchingBase); err != nil {
		return Snapshot{}, err
	}
	if err := notifyLog(onLog, "== fetching_base ==\nFetching base branch."); err != nil {
		return Snapshot{}, err
	}
	output, err = r.runContainer(ctx, workDir, env, "set -eu\ncd repo\ngit fetch origin \"$BASE_BRANCH:refs/remotes/origin/$BASE_BRANCH\" --depth 100")
	if err != nil {
		return Snapshot{}, fmt.Errorf("fetch base branch: %w", err)
	}
	if err := notifyCommandOutput(onLog, output); err != nil {
		return Snapshot{}, err
	}

	if err := notifyStage(onStage, StageDiffing); err != nil {
		return Snapshot{}, err
	}
	if err := notifyLog(onLog, "== diffing ==\nCalculating merge-base and branch diff."); err != nil {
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
	output, err = r.runContainer(ctx, workDir, env, diffScript)
	if err != nil {
		return Snapshot{}, fmt.Errorf("create branch diff: %w", err)
	}
	if err := notifyCommandOutput(onLog, output); err != nil {
		return Snapshot{}, err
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

func notifyLog(onLog func(string) error, entry string) error {
	if onLog == nil {
		return nil
	}
	if err := onLog(entry); err != nil {
		return fmt.Errorf("append runner log: %w", err)
	}
	return nil
}

func notifyCommandOutput(onLog func(string) error, output string) error {
	output = strings.TrimSpace(output)
	if output == "" {
		output = "Command completed without output."
	}
	return notifyLog(onLog, output)
}

func cleanWorkDir(workDir string) error {
	paths := []string{
		filepath.Join(workDir, "repo"),
		filepath.Join(workDir, "diff.patch"),
		filepath.Join(workDir, "tree.txt"),
		filepath.Join(workDir, ".runner-passwd"),
		filepath.Join(workDir, ".runner-group"),
	}
	for _, path := range paths {
		if err := os.RemoveAll(path); err != nil {
			return fmt.Errorf("clean review workdir: %w", err)
		}
	}
	return nil
}

func (r *DockerRunner) runContainer(ctx context.Context, workDir string, env map[string]string, script string) (string, error) {
	identityMounts, err := runnerIdentityMounts(workDir, r.user)
	if err != nil {
		return "", err
	}
	args := []string{
		"run", "--rm",
		"--entrypoint", "/bin/sh",
		"-v", workDir + ":/work",
		"-w", "/work",
	}
	args = append(args, identityMounts...)
	if r.user != "" {
		args = append(args, "--user", r.user)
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
			"-v", r.sshPath+":/tmp/.ssh:ro",
			"-e", "HOME=/tmp",
			"-e", "GIT_SSH_COMMAND=ssh -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o GlobalKnownHostsFile=/dev/null",
		)
	}
	args = append(args, r.image, "-c", script)
	if r.network != "" {
		args = append([]string{"run", "--rm", "--network", r.network}, args[2:]...)
	}

	cmd := exec.CommandContext(ctx, "docker", args...)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return string(output), fmt.Errorf("run repository container: %w: %s", err, string(output))
	}
	return string(output), nil
}

func runnerIdentityMounts(workDir, user string) ([]string, error) {
	if user == "" {
		return nil, nil
	}
	uid, gid, ok := strings.Cut(user, ":")
	if !ok {
		gid = uid
	}
	if uid == "" || gid == "" || strings.ContainsAny(uid+gid, "\n\r:") {
		return nil, fmt.Errorf("RUNNER_USER must be UID or UID:GID")
	}

	passwdPath := filepath.Join(workDir, ".runner-passwd")
	groupPath := filepath.Join(workDir, ".runner-group")
	passwd := fmt.Sprintf("runner:x:%s:%s:runner:/tmp:/bin/sh\n", uid, gid)
	group := fmt.Sprintf("runner:x:%s:\n", gid)
	if err := os.WriteFile(passwdPath, []byte(passwd), 0o644); err != nil {
		return nil, fmt.Errorf("write runner passwd file: %w", err)
	}
	if err := os.WriteFile(groupPath, []byte(group), 0o644); err != nil {
		return nil, fmt.Errorf("write runner group file: %w", err)
	}
	return []string{
		"-v", passwdPath + ":/etc/passwd:ro",
		"-v", groupPath + ":/etc/group:ro",
	}, nil
}
