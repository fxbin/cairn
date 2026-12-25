//go:build darwin || linux

// 回归离线项目投影双程序的纯声明、容器观察及唯一命令参数。无 Docker 或进程。
//
// Author: fxbin
package tools

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/contract"
)

func projectedPairTestProfileV1(t *testing.T) (ProjectedProgramPairProfileV1, []contract.VerificationCommandSpec) {
	t.Helper()
	commands := []contract.VerificationCommandSpec{}
	for _, v := range []struct {
		id   string
		argv []string
	}{
		{"read", []string{"/bin/cat", "readme.txt"}},
		{"check", []string{"/bin/grep", "-q", "fixture", "readme.txt"}},
	} {
		raw, err := canonicaljson.Marshal(contract.ExecArguments{Argv: v.argv, CWD: ".", TimeoutMS: 2000, MaxOutputBytes: 4096})
		if err != nil {
			t.Fatal(err)
		}
		commands = append(commands, contract.VerificationCommandSpec{ID: v.id, Arguments: raw})
	}
	fp, err := contract.FingerprintVerificationCommands(commands)
	if err != nil {
		t.Fatal(err)
	}
	return ProjectedProgramPairProfileV1{
		ProjectedProgramProfile: ProjectedProgramProfile{Backend: ExecBackendDocker, ImageID: "sha256:" + strings.Repeat("a", 64), MaxPIDs: 64, UID: 501, GID: 20, Network: "none", PullPolicy: "never", ReadOnlyRoot: true, WorkspaceMode: "git-free-recursive-readonly", Fallback: "deny", CommandsFingerprint: fp},
		DockerBinaryPath:        "/usr/local/bin/docker", DockerBinarySHA256: "sha256:" + strings.Repeat("b", 64), DockerSocketPath: "/tmp/local-docker.sock", DockerSocketDevice: 1, DockerSocketInode: 2, DockerDaemonID: "daemon-identity",
	}, commands
}

func TestProjectedPairOnlyExplicitCanonicalCommandsV1(t *testing.T) {
	profile, cmds := projectedPairTestProfileV1(t)
	if err := ValidateProjectedProgramPairProfileV1(profile, profile, cmds); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		change func(*ProjectedProgramPairProfileV1)
	}{
		{"switch uid", func(p *ProjectedProgramPairProfileV1) { p.UID++ }},
		{"switch socket", func(p *ProjectedProgramPairProfileV1) { p.DockerSocketInode++ }},
		{"switch image", func(p *ProjectedProgramPairProfileV1) { p.ImageID = "sha256:" + strings.Repeat("c", 64) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			current := profile
			tc.change(&current)
			if ValidateProjectedProgramPairProfileV1(profile, current, cmds) == nil {
				t.Fatal("accepted drift")
			}
		})
	}
	for _, tc := range []struct {
		name   string
		mutate func(*contract.ExecArguments)
	}{
		{"shell", func(a *contract.ExecArguments) { a.Argv = []string{"/bin/sh", "-c", "echo x"} }},
		{"mounted executable", func(a *contract.ExecArguments) { a.Argv = []string{"/workspace/bin/verify"} }},
		{"environment", func(a *contract.ExecArguments) { a.Env = map[string]string{} }},
		{"command path", func(a *contract.ExecArguments) { a.Argv[0] = "cat" }},
		{"timeout", func(a *contract.ExecArguments) { a.TimeoutMS = 600001 }},
		{"output", func(a *contract.ExecArguments) { a.MaxOutputBytes = 262145 }},
		{"cwd alias", func(a *contract.ExecArguments) { a.CWD = "/workspace" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args, err := projectedPairArgumentsV1(cmds[0])
			if err != nil {
				t.Fatal(err)
			}
			tc.mutate(&args)
			raw, e := canonicaljson.Marshal(args)
			if e != nil {
				t.Fatal(e)
			}
			other := append([]contract.VerificationCommandSpec(nil), cmds...)
			other[0].Arguments = raw
			fp, e := contract.FingerprintVerificationCommands(other)
			if e != nil {
				t.Fatal(e)
			}
			p := profile
			p.CommandsFingerprint = fp
			if ValidateProjectedProgramPairProfileV1(p, p, other) == nil {
				t.Fatal("accepted weaker pair")
			}
		})
	}
	duplicate := append([]contract.VerificationCommandSpec(nil), cmds...)
	duplicate[1].Arguments = duplicate[0].Arguments
	p := profile
	p.CommandsFingerprint, _ = contract.FingerprintVerificationCommands(duplicate)
	if ValidateProjectedProgramPairProfileV1(p, p, duplicate) == nil {
		t.Fatal("accepted identical argv")
	}
}

func TestLegacyProjectedProgramStillUnsupported(t *testing.T) {
	p, commands := projectedPairTestProfileV1(t)
	args, err := projectedPairArgumentsV1(commands[0])
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	one := []contract.VerificationCommandSpec{{ID: commands[0].ID, Arguments: raw}}
	legacy := p.ProjectedProgramProfile
	legacy.CommandsFingerprint, err = contract.FingerprintVerificationCommands(one)
	if err != nil {
		t.Fatal(err)
	}
	if e := CheckProjectedProgram(legacy, legacy, one); !errors.Is(e, errors.ErrUnsupported) {
		t.Fatalf("legacy contract was not unsupported: %v", e)
	}
}

func projectedPairTestContainerV1(t *testing.T) (projectedPairContainerV1, ProjectedProgramPairProfileV1, contract.ExecArguments, string, string, string) {
	t.Helper()
	p, cmds := projectedPairTestProfileV1(t)
	args, err := projectedPairArgumentsV1(cmds[0])
	if err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("c", 64)
	name := "cairn-project-pair-fixture"
	root := "/tmp/projected-view"
	raw := `{"Id":"` + id + `","Name":"/` + name + `","Image":"` + p.ImageID + `","Path":"/bin/cat","Args":["readme.txt"],"Config":{"User":"501:20","WorkingDir":"/workspace","Image":"` + p.ImageID + `","Entrypoint":["/bin/cat"],"Cmd":["readme.txt"],"Env":["HOME=/tmp","TMPDIR=/tmp","` + projectedPairDefaultPATHV1 + `"],"Labels":{"` + projectedPairOwnerLabelV1 + `":"` + name + `"},"Healthcheck":{"Test":["NONE"]}},"HostConfig":{"ReadonlyRootfs":true,"NetworkMode":"none","IpcMode":"private","CgroupnsMode":"private","Runtime":"runc","PidsLimit":64,"CapDrop":["ALL"],"SecurityOpt":["no-new-privileges"],"RestartPolicy":{"Name":"no"},"Tmpfs":{"/tmp":"rw,nosuid,nodev,size=64m"},"Mounts":[{"Type":"bind","Source":"` + root + `","Target":"/workspace","ReadOnly":true,"BindOptions":{"Propagation":"rprivate","ReadOnlyForceRecursive":true}}]},"Mounts":[{"Type":"bind","Source":"` + root + `","Destination":"/workspace","RW":false,"Propagation":"rprivate"}],"NetworkSettings":{"Networks":{"none":{}}},"State":{"Status":"created","StartedAt":"0001-01-01T00:00:00Z","FinishedAt":"0001-01-01T00:00:00Z"}}`
	var v projectedPairContainerV1
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		t.Fatal(err)
	}
	return v, p, args, root, id, name
}

func TestProjectedPairContainerObservedIsolationV1(t *testing.T) {
	v, p, args, root, id, name := projectedPairTestContainerV1(t)
	if !validProjectedPairContainerV1(v, p, args, root, id, name) || !projectedPairCreatedV1(v) {
		t.Fatal("expected strict created fixture")
	}
	argv := (&projectedPairDockerV1{profile: p}).createArgs(root, name, args)
	for _, flag := range []string{"--entrypoint", "--pull", "--user", "--no-healthcheck", "--read-only", "--network", "--cap-drop", "--security-opt", "--mount"} {
		if !slices.Contains(argv, flag) {
			t.Fatalf("missing required flag %s", flag)
		}
	}
	for _, tc := range []struct {
		name   string
		change func(*projectedPairContainerV1)
	}{
		{"missing recursive proof", func(v *projectedPairContainerV1) { v.HostConfig.Mounts[0].BindOptions.ReadOnlyForceRecursive = false }},
		{"actual writable", func(v *projectedPairContainerV1) { v.Mounts[0].RW = true }},
		{"network", func(v *projectedPairContainerV1) { v.HostConfig.NetworkMode = "host" }},
		{"privileged", func(v *projectedPairContainerV1) { v.HostConfig.Privileged = true }},
		{"image script", func(v *projectedPairContainerV1) { v.Path = "/bin/sh" }},
		{"unexpected environment", func(v *projectedPairContainerV1) { v.Config.Env = append(v.Config.Env, "EXTRA=1") }},
		{"outside mount", func(v *projectedPairContainerV1) { v.HostConfig.Binds = []string{"/tmp:/outside"} }},
		{"path identity", func(v *projectedPairContainerV1) { v.Mounts[0].Source = "/tmp/other" }},
		{"owner", func(v *projectedPairContainerV1) { v.Config.Labels[projectedPairOwnerLabelV1] = "other" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v, p, args, root, id, name := projectedPairTestContainerV1(t)
			tc.change(&v)
			if validProjectedPairContainerV1(v, p, args, root, id, name) {
				t.Fatal("accepted unsafe observation")
			}
		})
	}
	v.State.StartedAt = "bad"
	if projectedPairCreatedV1(v) || projectedPairTerminalV1(v) {
		t.Fatal("unknown time accepted")
	}
}

func TestProjectedPairImageRejectsHiddenConfigurationV1(t *testing.T) {
	p, _ := projectedPairTestProfileV1(t)
	var v projectedPairImageV1
	v.ID, v.OS = p.ImageID, "linux"
	v.Config.Env = []string{projectedPairDefaultPATHV1}
	if !validProjectedPairImageV1(v, p.ImageID) {
		t.Fatal("expected basic immutable image declaration")
	}
	v.Config.Volumes = map[string]json.RawMessage{"/tmp/extra": json.RawMessage("{}")}
	if validProjectedPairImageV1(v, p.ImageID) {
		t.Fatal("accepted implicit volume")
	}
	v.Config.Volumes = nil
	v.Config.Entrypoint = []string{"/bin/sh"}
	if validProjectedPairImageV1(v, p.ImageID) {
		t.Fatal("accepted hidden entrypoint")
	}
	v.Config.Entrypoint = nil
	v.Config.Env = append(v.Config.Env, "LD_PRELOAD=/x")
	if validProjectedPairImageV1(v, p.ImageID) {
		t.Fatal("accepted hidden environment")
	}
}
