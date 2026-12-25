// [INPUT]: 合成的类型声明和已知错误的计划 JSON，不读取实际仓库或运行命令。
// [OUTPUT]: 规范编码、审阅摘要和失败关闭回归。
// [POS]: 纯领域测试；不证明实际沙箱、进程或授权。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package workflow

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/fxbin/cairn/internal/canonicaljson"
	"github.com/fxbin/cairn/internal/contract"
)

func projectVerificationPairTestDigestV1(c string) string {
	return "sha256:" + strings.Repeat(c, 64)
}

func projectVerificationPairTestCommandV1(t *testing.T, id string, args []string) contract.VerificationCommandSpec {
	t.Helper()
	raw, err := canonicaljson.Marshal(contract.ExecArguments{Argv: args, CWD: ".", TimeoutMS: 1000, MaxOutputBytes: 2048})
	if err != nil {
		t.Fatal(err)
	}
	return contract.VerificationCommandSpec{ID: id, Arguments: raw}
}

func projectVerificationPairTestPlanV1(t *testing.T) ProjectVerificationPairPlanV1 {
	t.Helper()
	return ProjectVerificationPairPlanV1{
		Version: ProjectVerificationPairVersionV1, Mode: ProjectVerificationPairModeV1,
		LaunchID: "launch_reviewed", WorkspaceHash: projectVerificationPairTestDigestV1("a"),
		StateScopeHash: projectVerificationPairTestDigestV1("b"), TaskID: "task_reviewed", TaskRevision: 4,
		AcceptanceDigest: projectVerificationPairTestDigestV1("c"), CriterionID: "criterion-pair", ReadScope: ProjectVerificationPairReadScopeV1,
		Baseline: ProjectedPlanBaseline{Base: strings.Repeat("a", 40), Tree: strings.Repeat("b", 40),
			Observation: projectVerificationPairTestDigestV1("d"), Files: 2, Bytes: 20,
			Projection: "protected-absent-v1", Omitted: 1, ProtectedDigest: projectVerificationPairTestDigestV1("e"),
			ConfigFingerprint: projectVerificationPairTestDigestV1("f")},
		Program: ProjectVerificationPairProgramV1{ImageID: projectVerificationPairTestDigestV1("1"),
			UID: 501, GID: 20, MaxPIDs: 64, DockerBinaryPath: "/opt/bin/docker",
			DockerBinarySHA256: projectVerificationPairTestDigestV1("2"), DockerSocketPath: "/private/var/run/docker.sock",
			DockerDaemonID: "local-daemon-id", DockerSocketDevice: 123, DockerSocketInode: 456},
		Commands: []contract.VerificationCommandSpec{
			projectVerificationPairTestCommandV1(t, "check-a", []string{"/usr/bin/grep", "-Fx", "expected", "src/a.txt"}),
			projectVerificationPairTestCommandV1(t, "check-b", []string{"/usr/bin/wc", "-l", "src/b.txt"}),
		},
		Files: []ProjectVerificationPairFileV1{
			{Path: "src/a.txt", SHA256: projectVerificationPairTestDigestV1("3"), Bytes: 10, Mode: "100644"},
			{Path: "src/b.txt", SHA256: projectVerificationPairTestDigestV1("4"), Bytes: 10, Mode: "100644"},
		},
		MaxCommands: ProjectVerificationPairMaxCommandsV1,
	}
}

func TestProjectVerificationPairPlanV1CanonicalRoundTrip(t *testing.T) {
	p := projectVerificationPairTestPlanV1(t)
	raw, err := EncodeProjectVerificationPairPlanV1(p)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := DecodeProjectVerificationPairPlanV1(raw)
	if err != nil {
		t.Fatal(err)
	}
	again, err := EncodeProjectVerificationPairPlanV1(decoded)
	if err != nil || !bytes.Equal(raw, again) {
		t.Fatal("canonical plan drift", err)
	}
	digest, err := p.Digest()
	want, wantErr := canonicaljson.Fingerprint(projectVerificationPairDomainV1, p)
	decodedDigest, decodeErr := decoded.Digest()
	if err != nil || wantErr != nil || decodeErr != nil || digest != want || decodedDigest != digest {
		t.Fatal("review digest round trip")
	}
	for _, command := range p.Commands {
		args, err := ProjectVerificationPairCommandArgumentsV1(command)
		if err != nil || args.Env != nil || args.EnvRefs != nil || args.CWD != "." {
			t.Fatal("explicit command contract", err)
		}
	}
	// 角色顺序、实际本机身份、文件证据、配置或范围均必须进入审阅摘要。
	for name, change := range map[string]func(*ProjectVerificationPairPlanV1){
		"ordered-roles": func(v *ProjectVerificationPairPlanV1) { v.Commands[0], v.Commands[1] = v.Commands[1], v.Commands[0] },
		"workspace":     func(v *ProjectVerificationPairPlanV1) { v.WorkspaceHash = projectVerificationPairTestDigestV1("5") },
		"state":         func(v *ProjectVerificationPairPlanV1) { v.StateScopeHash = projectVerificationPairTestDigestV1("6") },
		"task":          func(v *ProjectVerificationPairPlanV1) { v.TaskRevision++ },
		"criterion":     func(v *ProjectVerificationPairPlanV1) { v.CriterionID = "other-criterion" },
		"commit":        func(v *ProjectVerificationPairPlanV1) { v.Baseline.Base = strings.Repeat("c", 40) },
		"observation": func(v *ProjectVerificationPairPlanV1) {
			v.Baseline.Observation = projectVerificationPairTestDigestV1("5")
		},
		"config": func(v *ProjectVerificationPairPlanV1) {
			v.Baseline.ConfigFingerprint = projectVerificationPairTestDigestV1("6")
		},
		"socket-inode": func(v *ProjectVerificationPairPlanV1) { v.Program.DockerSocketInode++ },
		"image":        func(v *ProjectVerificationPairPlanV1) { v.Program.ImageID = projectVerificationPairTestDigestV1("7") },
		"file":         func(v *ProjectVerificationPairPlanV1) { v.Files[0].SHA256 = projectVerificationPairTestDigestV1("8") },
	} {
		t.Run(name, func(t *testing.T) {
			candidate := projectVerificationPairTestPlanV1(t)
			change(&candidate)
			got, err := candidate.Digest()
			if err != nil || got == digest {
				t.Fatal("review digest did not pin", name, err)
			}
		})
	}
}

func TestProjectVerificationPairPlanV1InvalidDeclarations(t *testing.T) {
	for name, change := range map[string]func(*ProjectVerificationPairPlanV1){
		"version":                    func(p *ProjectVerificationPairPlanV1) { p.Version++ },
		"mode":                       func(p *ProjectVerificationPairPlanV1) { p.Mode = "task-parallel-v2" },
		"scope-narrower-than-actual": func(p *ProjectVerificationPairPlanV1) { p.ReadScope = "only-pinned-files" },
		"launch":                     func(p *ProjectVerificationPairPlanV1) { p.LaunchID = "../bad" },
		"workspace-zero-digest":      func(p *ProjectVerificationPairPlanV1) { p.WorkspaceHash = projectVerificationPairTestDigestV1("0") },
		"state":                      func(p *ProjectVerificationPairPlanV1) { p.StateScopeHash = "" },
		"task":                       func(p *ProjectVerificationPairPlanV1) { p.TaskID = "task_" },
		"task-revision":              func(p *ProjectVerificationPairPlanV1) { p.TaskRevision = math.MaxUint64 },
		"acceptance":                 func(p *ProjectVerificationPairPlanV1) { p.AcceptanceDigest = "" },
		"criterion-empty":            func(p *ProjectVerificationPairPlanV1) { p.CriterionID = "" },
		"criterion-invalid":          func(p *ProjectVerificationPairPlanV1) { p.CriterionID = "bad/criterion" },
		"criterion-overlong":         func(p *ProjectVerificationPairPlanV1) { p.CriterionID = strings.Repeat("c", 65) },
		"commit":                     func(p *ProjectVerificationPairPlanV1) { p.Baseline.Base = "short" },
		"tree":                       func(p *ProjectVerificationPairPlanV1) { p.Baseline.Tree = strings.Repeat("A", 40) },
		"projection":                 func(p *ProjectVerificationPairPlanV1) { p.Baseline.Projection = "all" },
		"config-case": func(p *ProjectVerificationPairPlanV1) {
			p.Baseline.ConfigFingerprint = projectVerificationPairTestDigestV1("A")
		},
		"image-tag":       func(p *ProjectVerificationPairPlanV1) { p.Program.ImageID = "alpine:latest" },
		"uid":             func(p *ProjectVerificationPairPlanV1) { p.Program.UID = 0 },
		"gid":             func(p *ProjectVerificationPairPlanV1) { p.Program.GID = math.MaxUint32 },
		"pids":            func(p *ProjectVerificationPairPlanV1) { p.Program.MaxPIDs = 1025 },
		"binary-relative": func(p *ProjectVerificationPairPlanV1) { p.Program.DockerBinaryPath = "docker" },
		"binary-digest":   func(p *ProjectVerificationPairPlanV1) { p.Program.DockerBinarySHA256 = "" },
		"socket-tcp":      func(p *ProjectVerificationPairPlanV1) { p.Program.DockerSocketPath = "tcp://localhost:2375" },
		"socket-alias":    func(p *ProjectVerificationPairPlanV1) { p.Program.DockerSocketPath = "/private/../var/run/docker.sock" },
		"socket-device":   func(p *ProjectVerificationPairPlanV1) { p.Program.DockerSocketDevice = 0 },
		"socket-inode":    func(p *ProjectVerificationPairPlanV1) { p.Program.DockerSocketInode = 0 },
		"daemon":          func(p *ProjectVerificationPairPlanV1) { p.Program.DockerDaemonID = "id with spaces" },
		"cap":             func(p *ProjectVerificationPairPlanV1) { p.MaxCommands = 3 },
		"command-count":   func(p *ProjectVerificationPairPlanV1) { p.Commands = p.Commands[:1] },
		"duplicate-id":    func(p *ProjectVerificationPairPlanV1) { p.Commands[1].ID = p.Commands[0].ID },
		"duplicate-argv": func(p *ProjectVerificationPairPlanV1) {
			args, err := ProjectVerificationPairCommandArgumentsV1(p.Commands[0])
			if err != nil {
				t.Fatal(err)
			}
			args.TimeoutMS++
			p.Commands[1].Arguments, err = canonicaljson.Marshal(args)
			if err != nil {
				t.Fatal(err)
			}
		},
		"file-count":          func(p *ProjectVerificationPairPlanV1) { p.Files = nil },
		"file-order":          func(p *ProjectVerificationPairPlanV1) { p.Files[0], p.Files[1] = p.Files[1], p.Files[0] },
		"duplicate-file-case": func(p *ProjectVerificationPairPlanV1) { p.Files[0].Path = "SRC/B.TXT" },
		"file-traversal":      func(p *ProjectVerificationPairPlanV1) { p.Files[0].Path = "../a.txt" },
		"protected-file":      func(p *ProjectVerificationPairPlanV1) { p.Files[0].Path = ".env.local" },
		"git-file":            func(p *ProjectVerificationPairPlanV1) { p.Files[0].Path = ".git/config" },
		"file-digest":         func(p *ProjectVerificationPairPlanV1) { p.Files[0].SHA256 = "" },
		"file-mode":           func(p *ProjectVerificationPairPlanV1) { p.Files[0].Mode = "120000" },
		"file-bytes":          func(p *ProjectVerificationPairPlanV1) { p.Files[0].Bytes++ },
	} {
		t.Run(name, func(t *testing.T) {
			p := projectVerificationPairTestPlanV1(t)
			change(&p)
			if err := p.Validate(); !errors.Is(err, ErrProjectVerificationPairPlanV1) {
				t.Fatalf("invalid declaration accepted: %v", err)
			}
			if _, err := p.Digest(); !errors.Is(err, ErrProjectVerificationPairPlanV1) {
				t.Fatalf("invalid digest accepted: %v", err)
			}
		})
	}
}

func TestProjectVerificationPairPlanV1ExplicitCanonicalArguments(t *testing.T) {
	for name, args := range map[string]contract.ExecArguments{
		"relative":             {Argv: []string{"grep", "x", "a.txt"}, CWD: ".", TimeoutMS: 10, MaxOutputBytes: 10},
		"shell":                {Argv: []string{"/bin/sh", "-c", "echo x"}, CWD: ".", TimeoutMS: 10, MaxOutputBytes: 10},
		"workspace-executable": {Argv: []string{"/workspace/run"}, CWD: ".", TimeoutMS: 10, MaxOutputBytes: 10},
		"database-client":      {Argv: []string{"/usr/bin/psql"}, CWD: ".", TimeoutMS: 10, MaxOutputBytes: 10},
		"network-client":       {Argv: []string{"/usr/bin/curl", "https://example.invalid"}, CWD: ".", TimeoutMS: 10, MaxOutputBytes: 10},
		"inline-node":          {Argv: []string{"/usr/bin/node", "-e", "1"}, CWD: ".", TimeoutMS: 10, MaxOutputBytes: 10},
		"root-alias":           {Argv: []string{"/usr/bin/grep", "x"}, CWD: "/workspace", TimeoutMS: 10, MaxOutputBytes: 10},
		"other-cwd":            {Argv: []string{"/usr/bin/grep", "x"}, CWD: "src", TimeoutMS: 10, MaxOutputBytes: 10},
		"empty":                {Argv: []string{"/usr/bin/grep", ""}, CWD: ".", TimeoutMS: 10, MaxOutputBytes: 10},
		"control":              {Argv: []string{"/usr/bin/grep", "x\ny"}, CWD: ".", TimeoutMS: 10, MaxOutputBytes: 10},
		"timeout":              {Argv: []string{"/usr/bin/grep", "x"}, CWD: ".", TimeoutMS: 600001, MaxOutputBytes: 10},
		"output":               {Argv: []string{"/usr/bin/grep", "x"}, CWD: ".", TimeoutMS: 10, MaxOutputBytes: 262145},
		"environment":          {Argv: []string{"/usr/bin/grep", "x"}, CWD: ".", TimeoutMS: 10, MaxOutputBytes: 10, Env: map[string]string{"HOME": "/tmp"}},
		"empty-env":            {Argv: []string{"/usr/bin/grep", "x"}, CWD: ".", TimeoutMS: 10, MaxOutputBytes: 10, Env: map[string]string{}},
		"env-ref":              {Argv: []string{"/usr/bin/grep", "x"}, CWD: ".", TimeoutMS: 10, MaxOutputBytes: 10, EnvRefs: map[string]string{"VALUE": "reference"}},
	} {
		t.Run(name, func(t *testing.T) {
			raw, err := canonicaljson.Marshal(args)
			if err != nil {
				t.Fatal(err)
			}
			_, err = ProjectVerificationPairCommandArgumentsV1(contract.VerificationCommandSpec{ID: "check-a", Arguments: raw})
			if !errors.Is(err, ErrProjectVerificationPairPlanV1) {
				t.Fatal("invalid arguments accepted", err)
			}
		})
	}
	for name, raw := range map[string]string{
		"defaults":           `{"argv":["/usr/bin/grep","x"]}`,
		"duplicate":          `{"argv":["/usr/bin/grep","x"],"cwd":".","cwd":".","env":null,"max_output_bytes":10,"timeout_ms":10}`,
		"unknown":            `{"argv":["/usr/bin/grep","x"],"cwd":".","env":null,"extra":true,"max_output_bytes":10,"timeout_ms":10}`,
		"noncanonical-order": `{"cwd":".","argv":["/usr/bin/grep","x"],"env":null,"max_output_bytes":10,"timeout_ms":10}`,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ProjectVerificationPairCommandArgumentsV1(contract.VerificationCommandSpec{ID: "check-a", Arguments: json.RawMessage(raw)})
			if !errors.Is(err, ErrProjectVerificationPairPlanV1) {
				t.Fatal("noncanonical/implicit arguments accepted", err)
			}
		})
	}
}

func TestProjectVerificationPairPlanV1RejectsNoncanonicalRaw(t *testing.T) {
	plan := projectVerificationPairTestPlanV1(t)
	raw, err := EncodeProjectVerificationPairPlanV1(plan)
	if err != nil {
		t.Fatal(err)
	}
	noncanonical, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	missingCriterion := bytes.Replace(raw, []byte(`"criterion_id":"criterion-pair",`), nil, 1)
	if bytes.Equal(missingCriterion, raw) {
		t.Fatal("fixture missing criterion field")
	}
	for name, invalid := range map[string][]byte{
		"missing-criterion":        missingCriterion,
		"space":                    append(append([]byte{}, raw...), ' '),
		"ordinary-struct-encoding": noncanonical,
		"duplicate":                append([]byte(`{"version":1,`), raw[1:]...),
		"unknown":                  append([]byte(`{"unknown":true,`), raw[1:]...),
		"trailing-object":          append(append([]byte{}, raw...), []byte("{}")...),
		"over-limit":               bytes.Repeat([]byte(" "), ProjectVerificationPairMaxPlanBytesV1+1),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := DecodeProjectVerificationPairPlanV1(invalid); !errors.Is(err, ErrProjectVerificationPairPlanV1) {
				t.Fatal("noncanonical plan accepted", err)
			}
		})
	}
}
