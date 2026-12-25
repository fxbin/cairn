//go:build darwin || linux

package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/fxbin/cairn/internal/app"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/contract"
)

// projectVerificationTestEnvelope 构造完全虚构的纯解析输入；不读目录或启动 Docker。
func projectVerificationTestEnvelope() projectVerificationEnvelope {
	cfg := config.Defaults()
	cfg.Provider.BaseURL = "https://offline.invalid/v1"
	cfg.Provider.Model = "reviewed-model-label"
	cfg.Provider.Protocol = config.ProtocolOpenAIChatCompletions
	cfg.Provider.APIKeyEnv = "PROJECT_VERIFY_UNUSED_KEY"
	cfg.Policy.EnvAllow = nil
	cfg.Verification.VolatilePaths = nil
	cfg.Sandbox.Backend = "docker"
	cfg.Sandbox.DockerImage = "sha256:" + strings.Repeat("1", 64)
	cfg.Verification.Commands = []config.VerificationCommand{
		{ID: "check-a", Argv: []string{"/usr/bin/true"}, CWD: ".", Timeout: "30s", MaxOutputBytes: 1024},
		{ID: "check-b", Argv: []string{"/usr/bin/false"}, CWD: ".", Timeout: "30s", MaxOutputBytes: 1024},
	}
	r := &app.ProjectVerificationPairRequest{TaskID: "task_example", LaunchID: "pair-example", Anchor: app.TaskPlanReviewAnchor{TaskRevision: 2, DefinitionRevision: 1, Digest: "sha256:" + strings.Repeat("2", 64)}}
	r.FilePaths = []string{"backend/a.py", "backend/b.py"}
	r.CriterionID = "criterion-a"
	r.Program.ImageID = cfg.Sandbox.DockerImage
	r.Program.UID = 1000
	r.Program.GID = 1000
	r.Program.MaxPIDs = cfg.Sandbox.MaxPIDs
	r.Program.DockerBinaryPath = "/usr/local/bin/docker"
	r.Program.DockerBinarySHA256 = "sha256:" + strings.Repeat("3", 64)
	r.Program.DockerSocketPath = "/var/run/docker.sock"
	r.Program.DockerDaemonID = "example-daemon"
	r.Program.DockerSocketDevice = 42
	r.Program.DockerSocketInode = 43
	return projectVerificationEnvelope{Version: 1, Phase: "preview", Workspace: "/example/workspace", StateDir: "/example/state", Config: cfg, ConfigFingerprint: cfg.Fingerprint(), Request: r}
}

func projectVerificationTestBytes(t *testing.T, e projectVerificationEnvelope) []byte {
	t.Helper()
	raw, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestProjectVerificationEnvelopeExplicitPhases(t *testing.T) {
	e := projectVerificationTestEnvelope()
	if _, err := readProjectVerificationEnvelope("preview", bytes.NewReader(projectVerificationTestBytes(t, e))); err != nil {
		t.Fatal(err)
	}
	e.Phase = "run"
	e.Approval = &app.ProjectVerificationPairApproval{ReviewDigest: "sha256:" + strings.Repeat("4", 64), PlanDigest: "sha256:" + strings.Repeat("5", 64), Fingerprints: [2]string{"sha256:" + strings.Repeat("6", 64), "sha256:" + strings.Repeat("7", 64)}}
	if _, err := readProjectVerificationEnvelope("run", bytes.NewReader(append(projectVerificationTestBytes(t, e), '\n'))); err != nil {
		t.Fatal(err)
	}
	e.Phase = "review"
	e.Request = nil
	e.Approval = nil
	e.Review = &app.ProjectVerificationPairReviewRequest{LaunchID: "pair-example", ExpectedPlanDigest: "sha256:" + strings.Repeat("5", 64), CriterionID: "criterion-a"}
	if _, err := readProjectVerificationEnvelope("review", bytes.NewReader(projectVerificationTestBytes(t, e))); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "invalid criterion"} {
		e.Review.CriterionID = bad
		if _, err := readProjectVerificationEnvelope("review", bytes.NewReader(projectVerificationTestBytes(t, e))); err == nil {
			t.Fatal("accepted missing or invalid review criterion")
		}
	}
}

func TestProjectVerificationEnvelopeRejectsUnsafeAndAmbiguousConfig(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*projectVerificationEnvelope)
	}{
		{"wrong-version", func(e *projectVerificationEnvelope) { e.Version = 2 }},
		{"wrong-phase", func(e *projectVerificationEnvelope) { e.Phase = "run" }},
		{"default-workspace", func(e *projectVerificationEnvelope) { e.Workspace = "" }},
		{"relative-state", func(e *projectVerificationEnvelope) { e.StateDir = "state" }},
		{"nested-state", func(e *projectVerificationEnvelope) { e.StateDir = e.Workspace + "/state" }},
		{"unclean-path", func(e *projectVerificationEnvelope) { e.Workspace = "/example/workspace/../workspace" }},
		{"profile-default-fallback", func(e *projectVerificationEnvelope) { e.Config.Profile = "" }},
		{"preset-default-fallback", func(e *projectVerificationEnvelope) { e.Config.Preset = "" }},
		{"wrong-fingerprint", func(e *projectVerificationEnvelope) { e.ConfigFingerprint = "sha256:" + strings.Repeat("9", 64) }},
		{"unsupported-protocol", func(e *projectVerificationEnvelope) { e.Config.Provider.Protocol = "unknown" }},
		{"missing-protocol", func(e *projectVerificationEnvelope) { e.Config.Provider.Protocol = "" }},
		{"literal-key", func(e *projectVerificationEnvelope) { e.Config.Provider.APIKeyEnv = "sk-syntheticsecret000000" }},
		{"provider-userinfo", func(e *projectVerificationEnvelope) {
			e.Config.Provider.BaseURL = "https://user:dummy@offline.invalid/v1"
		}},
		{"provider-query", func(e *projectVerificationEnvelope) {
			e.Config.Provider.BaseURL = "https://offline.invalid/v1?key=dummy"
		}},
		{"provider-use", func(e *projectVerificationEnvelope) { e.Config.Provider.Use = "another" }},
		{"prompt-file", func(e *projectVerificationEnvelope) { e.Config.Prompt.SystemPromptFile = "/outside/sensitive" }},
		{"prompt-text", func(e *projectVerificationEnvelope) { e.Config.Prompt.SystemPrompt = "message" }},
		{"resolution", func(e *projectVerificationEnvelope) {
			e.Config.Resolution = []config.ResolutionEntry{{Field: "unknown", Value: "abc", Source: "env"}}
		}},
		{"mode", func(e *projectVerificationEnvelope) { e.Config.ActiveMode = "other" }},
		{"telemetry", func(e *projectVerificationEnvelope) { e.Config.Telemetry.Enabled = true }},
		{"tools", func(e *projectVerificationEnvelope) { e.Config.Tools.Web = true }},
		{"env-allow", func(e *projectVerificationEnvelope) { e.Config.Policy.EnvAllow = []string{"PATH"} }},
		{"automatic", func(e *projectVerificationEnvelope) { e.Config.Verification.AutoAfterPatch = true }},
		{"host-fallback", func(e *projectVerificationEnvelope) { e.Config.Sandbox.Backend = "host" }},
		{"exec-allow", func(e *projectVerificationEnvelope) { e.Config.Policy.Exec = "allow" }},
		{"missing-timeout", func(e *projectVerificationEnvelope) { e.Config.Verification.Commands[0].Timeout = "" }},
		{"command-env", func(e *projectVerificationEnvelope) {
			e.Config.Verification.Commands[0].Env = map[string]string{"FOO": "BAR"}
		}},
		{"secret-flag", func(e *projectVerificationEnvelope) {
			e.Config.Verification.Commands[0].Argv = append(e.Config.Verification.Commands[0].Argv, "--api-key", "dummy")
		}},
		{"missing-file-pins", func(e *projectVerificationEnvelope) { e.Request.FilePaths = nil }},
		{"empty-file-pins", func(e *projectVerificationEnvelope) { e.Request.FilePaths = []string{} }},
		{"too-many-file-pins", func(e *projectVerificationEnvelope) {
			e.Request.FilePaths = make([]string, 65)
			for i := range e.Request.FilePaths {
				e.Request.FilePaths[i] = fmt.Sprintf("file-%03d", i)
			}
		}},
		{"unordered-file-pins", func(e *projectVerificationEnvelope) { e.Request.FilePaths = []string{"b", "a"} }},
		{"duplicated-file-pin", func(e *projectVerificationEnvelope) { e.Request.FilePaths = []string{"a", "a"} }},
		{"casefold-file-pin", func(e *projectVerificationEnvelope) { e.Request.FilePaths = []string{"A", "a"} }},
		{"absolute-file-pin", func(e *projectVerificationEnvelope) { e.Request.FilePaths = []string{"/outside"} }},
		{"traversal-file-pin", func(e *projectVerificationEnvelope) { e.Request.FilePaths = []string{"../outside"} }},
		{"unclean-file-pin", func(e *projectVerificationEnvelope) { e.Request.FilePaths = []string{"a/../b"} }},
		{"backslash-file-pin", func(e *projectVerificationEnvelope) { e.Request.FilePaths = []string{"a\\b"} }},
		{"trailing-slash-file-pin", func(e *projectVerificationEnvelope) { e.Request.FilePaths = []string{"a/"} }},
		{"missing-criterion", func(e *projectVerificationEnvelope) { e.Request.CriterionID = "" }},
		{"malformed-criterion", func(e *projectVerificationEnvelope) { e.Request.CriterionID = "invalid criterion" }},
		{"credential-shape-criterion", func(e *projectVerificationEnvelope) { e.Request.CriterionID = "sk-syntheticcredential00000" }},
		{"missing-anchor", func(e *projectVerificationEnvelope) { e.Request.Anchor.TaskRevision = 0 }},
		{"image-mismatch", func(e *projectVerificationEnvelope) { e.Request.Program.ImageID = "sha256:" + strings.Repeat("8", 64) }},
		{"mixed-approval", func(e *projectVerificationEnvelope) { e.Approval = &app.ProjectVerificationPairApproval{} }},
		{"mixed-review", func(e *projectVerificationEnvelope) { e.Review = &app.ProjectVerificationPairReviewRequest{} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := projectVerificationTestEnvelope()
			tc.change(&e)
			if _, err := readProjectVerificationEnvelope("preview", bytes.NewReader(projectVerificationTestBytes(t, e))); err == nil {
				t.Fatal("accepted invalid explicit envelope")
			}
		})
	}
}

func TestProjectVerificationEnvelopeRejectsUncanonicalAndOversized(t *testing.T) {
	raw := projectVerificationTestBytes(t, projectVerificationTestEnvelope())
	for _, bad := range [][]byte{
		append([]byte(" "), raw...),
		append(append([]byte{}, raw...), []byte("{}")...),
		[]byte(strings.Replace(string(raw), `"version":1`, `"version":1,"version":1`, 1)),
		[]byte(strings.Replace(string(raw), `"version":1`, `"Version":1`, 1)),
		[]byte(strings.Replace(string(raw), `"phase":"preview"`, `"phase":"preview","api_key":"synthetic"`, 1)),
		[]byte(strings.Repeat("x", projectVerificationInputLimit+1)),
	} {
		if _, err := readProjectVerificationEnvelope("preview", bytes.NewReader(bad)); err == nil {
			t.Fatal("accepted noncanonical input")
		}
	}
}

func TestProjectVerificationEnvelopeRejectsMissingMixedOrRepeatedAsk(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*projectVerificationEnvelope)
	}{
		{"missing-run-criterion", func(e *projectVerificationEnvelope) { e.Request.CriterionID = "" }},
		{"invalid-run-criterion", func(e *projectVerificationEnvelope) { e.Request.CriterionID = "not allowed" }},
		{"missing-approval", func(e *projectVerificationEnvelope) { e.Approval = nil }},
		{"missing-review-digest", func(e *projectVerificationEnvelope) { e.Approval.ReviewDigest = "" }},
		{"missing-plan-digest", func(e *projectVerificationEnvelope) { e.Approval.PlanDigest = "" }},
		{"missing-second-ask", func(e *projectVerificationEnvelope) { e.Approval.Fingerprints[1] = "" }},
		{"repeat-ask", func(e *projectVerificationEnvelope) { e.Approval.Fingerprints[1] = e.Approval.Fingerprints[0] }},
		{"mixed-review", func(e *projectVerificationEnvelope) { e.Review = &app.ProjectVerificationPairReviewRequest{} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := projectVerificationTestEnvelope()
			e.Phase = "run"
			e.Approval = &app.ProjectVerificationPairApproval{
				ReviewDigest: "sha256:" + strings.Repeat("4", 64),
				PlanDigest:   "sha256:" + strings.Repeat("5", 64),
				Fingerprints: [2]string{"sha256:" + strings.Repeat("6", 64), "sha256:" + strings.Repeat("7", 64)},
			}
			tc.change(&e)
			if _, err := readProjectVerificationEnvelope("run", bytes.NewReader(projectVerificationTestBytes(t, e))); err == nil {
				t.Fatal("accepted mixed or missing approval")
			}
		})
	}
	// Verbatim invalid JSON with a third fingerprint must not be silently truncated by a fixed array decoder.
	e := projectVerificationTestEnvelope()
	e.Phase = "run"
	e.Approval = &app.ProjectVerificationPairApproval{ReviewDigest: "sha256:" + strings.Repeat("4", 64), PlanDigest: "sha256:" + strings.Repeat("5", 64), Fingerprints: [2]string{"sha256:" + strings.Repeat("6", 64), "sha256:" + strings.Repeat("7", 64)}}
	raw := string(projectVerificationTestBytes(t, e))
	last := `"sha256:` + strings.Repeat("7", 64) + `"]`
	if !strings.Contains(raw, last) {
		t.Fatal("unexpected typed wire")
	}
	bad := strings.Replace(raw, last, `"sha256:`+strings.Repeat("7", 64)+`","sha256:`+strings.Repeat("8", 64)+`"]`, 1)
	if _, err := readProjectVerificationEnvelope("run", strings.NewReader(bad)); err == nil {
		t.Fatal("accepted extra approval fingerprint")
	}
}

func TestProjectVerificationDispatcherRejectsUnsafeInvocationBeforeStdin(t *testing.T) {
	for _, tail := range [][]string{
		{}, {"--help"}, {"run"}, {"preview", "--config", "outside-config"},
		{"run", "--stdin", "--config", "outside-config"}, {"review", "--stdin", "--workspace", "/outside"},
		{"unknown", "--stdin"}, {"preview", "--stdin", "--stdin"}, {"run", "--stdin=true"},
		{"approve", "--stdin"}, {"local-create", "--config", "outside-config"}, {"local-save-plan", "--stdin", "--force"}, {"local-plan"},
	} {
		var out, stderr bytes.Buffer
		args := append([]string{"workflow", "project-verify"}, tail...)
		if code := Run(context.Background(), args, &out, &stderr); code != ExitUsage || out.Len() != 0 ||
			!strings.Contains(stderr.String(), "workflow project-verify") || strings.Contains(stderr.String(), "outside-config") {
			t.Fatalf("unsafe invocation did not reject before reading stdin: %v", tail)
		}
	}
}

func TestProjectVerificationLocalPreparationExplicitPhases(t *testing.T) {
	e := projectVerificationTestEnvelope()
	e.Request = nil
	base := strings.Repeat("a", 40)
	e.Phase = "local-create"
	e.LocalCreate = &projectVerificationLocalCreate{LocalBase: base, Goal: "Review two frozen checks", Criterion: contract.AcceptanceCriterion{ID: "criterion-a", Statement: "Both checks must pass", Required: true, Checks: []string{"check-a", "check-b"}}}
	if _, err := readProjectVerificationEnvelope(e.Phase, bytes.NewReader(projectVerificationTestBytes(t, e))); err != nil {
		t.Fatal(err)
	}
	e.Phase = "local-plan"
	e.LocalCreate = nil
	e.LocalPlan = &projectVerificationLocalPlan{LocalBase: base, TaskID: "task_example", TaskRevision: 1, ExpectedDefinitionRevision: 0}
	if _, err := readProjectVerificationEnvelope(e.Phase, bytes.NewReader(projectVerificationTestBytes(t, e))); err != nil {
		t.Fatal(err)
	}
	e.Phase = "local-save-plan"
	e.LocalPlan = nil
	e.LocalSavePlan = &projectVerificationLocalSave{LocalBase: base, TaskID: "task_example", TaskRevision: 1, ExpectedDefinitionRevision: 0, PlanDigest: "sha256:" + strings.Repeat("3", 64)}
	if _, err := readProjectVerificationEnvelope(e.Phase, bytes.NewReader(projectVerificationTestBytes(t, e))); err != nil {
		t.Fatal(err)
	}
}

func TestProjectVerificationLocalPreparationRejectsMixedUnreviewedOrDefault(t *testing.T) {
	base := strings.Repeat("a", 40)
	create := func() projectVerificationEnvelope {
		e := projectVerificationTestEnvelope()
		e.Request = nil
		e.Phase = "local-create"
		e.LocalCreate = &projectVerificationLocalCreate{LocalBase: base, Goal: "Review two frozen checks", Criterion: contract.AcceptanceCriterion{ID: "criterion-a", Statement: "Both checks must pass", Required: true, Checks: []string{"check-a", "check-b"}}}
		return e
	}
	for _, tc := range []struct {
		name   string
		change func(*projectVerificationEnvelope)
	}{
		{"default-base", func(e *projectVerificationEnvelope) { e.LocalCreate.LocalBase = "" }},
		{"head-base", func(e *projectVerificationEnvelope) { e.LocalCreate.LocalBase = "HEAD" }},
		{"short-base", func(e *projectVerificationEnvelope) { e.LocalCreate.LocalBase = "abcdef" }},
		{"zero-base", func(e *projectVerificationEnvelope) { e.LocalCreate.LocalBase = strings.Repeat("0", 40) }},
		{"uppercase-base", func(e *projectVerificationEnvelope) { e.LocalCreate.LocalBase = strings.Repeat("A", 40) }},
		{"missing-goal", func(e *projectVerificationEnvelope) { e.LocalCreate.Goal = "" }},
		{"credential-goal", func(e *projectVerificationEnvelope) { e.LocalCreate.Goal = "sk-examplecredential123456" }},
		{"optional-only", func(e *projectVerificationEnvelope) { e.LocalCreate.Criterion.Required = false }},
		{"wrong-criterion-id", func(e *projectVerificationEnvelope) { e.LocalCreate.Criterion.ID = "x y" }},
		{"missing-statement", func(e *projectVerificationEnvelope) { e.LocalCreate.Criterion.Statement = "" }},
		{"one-check", func(e *projectVerificationEnvelope) { e.LocalCreate.Criterion.Checks = []string{"check-a"} }},
		{"repeat-check", func(e *projectVerificationEnvelope) { e.LocalCreate.Criterion.Checks = []string{"check-a", "check-a"} }},
		{"foreign-check", func(e *projectVerificationEnvelope) { e.LocalCreate.Criterion.Checks = []string{"check-a", "check-c"} }},
		{"mixed-pair", func(e *projectVerificationEnvelope) { e.Request = projectVerificationTestEnvelope().Request }},
		{"mixed-approval", func(e *projectVerificationEnvelope) { e.Approval = &app.ProjectVerificationPairApproval{} }},
		{"mixed-plan", func(e *projectVerificationEnvelope) { e.LocalPlan = &projectVerificationLocalPlan{} }},
		{"mixed-save", func(e *projectVerificationEnvelope) { e.LocalSavePlan = &projectVerificationLocalSave{} }},
		{"wrong-phase", func(e *projectVerificationEnvelope) { e.Phase = "preview" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := create()
			tc.change(&e)
			if _, err := readProjectVerificationEnvelope("local-create", bytes.NewReader(projectVerificationTestBytes(t, e))); err == nil {
				t.Fatal("accepted invalid local create")
			}
		})
	}
	// The local record never accepts an IssueSource (unknown canonical JSON).
	raw := string(projectVerificationTestBytes(t, create()))
	bad := strings.Replace(raw, `"local_create":{`, `"local_create":{"issue_source":{"repository":"fxbin/cairn"},`, 1)
	if _, err := readProjectVerificationEnvelope("local-create", strings.NewReader(bad)); err == nil {
		t.Fatal("accepted an invented Issue source")
	}
	e := create()
	e.LocalCreate = nil
	e.Phase = "local-plan"
	e.LocalPlan = &projectVerificationLocalPlan{LocalBase: base, TaskID: "task_example", TaskRevision: 1, ExpectedDefinitionRevision: 0}
	for _, bad := range []string{
		strings.Replace(string(projectVerificationTestBytes(t, e)), `,"expected_definition_revision":0`, "", 1),
		strings.Replace(string(projectVerificationTestBytes(t, e)), `"task_revision":1`, `"task_revision":0`, 1),
		strings.Replace(string(projectVerificationTestBytes(t, e)), `"task_id":"task_example"`, `"task_id":""`, 1),
	} {
		if _, err := readProjectVerificationEnvelope("local-plan", strings.NewReader(bad)); err == nil {
			t.Fatal("accepted missing local plan identity")
		}
	}
	e.LocalPlan = nil
	e.Phase = "local-save-plan"
	e.LocalSavePlan = &projectVerificationLocalSave{LocalBase: base, TaskID: "task_example", TaskRevision: 1, ExpectedDefinitionRevision: 0}
	if _, err := readProjectVerificationEnvelope(e.Phase, bytes.NewReader(projectVerificationTestBytes(t, e))); err == nil {
		t.Fatal("saved unreviewed plan digest")
	}
}

func TestProjectVerificationLocalBasePreservesLegacyCanonicalRequest(t *testing.T) {
	e := projectVerificationTestEnvelope()
	prior := projectVerificationTestBytes(t, e)
	// Compare old typed layout explicitly; new optional local fields cannot alter legacy packets.
	type oldRequest struct {
		TaskID      app.TaskID                         `json:"task_id"`
		Anchor      app.TaskPlanReviewAnchor           `json:"anchor"`
		LaunchID    string                             `json:"launch_id"`
		Program     app.ProjectVerificationPairProgram `json:"program"`
		FilePaths   []string                           `json:"file_paths"`
		CriterionID string                             `json:"criterion_id"`
	}
	type oldEnvelope struct {
		Version           int                                       `json:"version"`
		Phase             string                                    `json:"phase"`
		Workspace         string                                    `json:"workspace"`
		StateDir          string                                    `json:"state_dir"`
		ConfigFingerprint string                                    `json:"config_fingerprint"`
		Config            config.Config                             `json:"configuration"`
		Request           *oldRequest                               `json:"request,omitempty"`
		Approval          *app.ProjectVerificationPairApproval      `json:"approval,omitempty"`
		Review            *app.ProjectVerificationPairReviewRequest `json:"review,omitempty"`
	}
	old := oldEnvelope{Version: e.Version, Phase: e.Phase, Workspace: e.Workspace, StateDir: e.StateDir, ConfigFingerprint: e.ConfigFingerprint, Config: e.Config, Request: &oldRequest{
		TaskID: e.Request.TaskID, Anchor: e.Request.Anchor, LaunchID: e.Request.LaunchID, Program: e.Request.Program, FilePaths: e.Request.FilePaths, CriterionID: e.Request.CriterionID}}
	original, err := json.Marshal(old)
	if err != nil || !bytes.Equal(original, prior) {
		t.Fatal("legacy canonical bytes changed")
	}
	if bytes.Contains(prior, []byte(`"local_base"`)) || bytes.Contains(prior, []byte(`"local_create"`)) {
		t.Fatal("legacy Issue packet changed")
	}
	if _, err := readProjectVerificationEnvelope("preview", bytes.NewReader(prior)); err != nil {
		t.Fatal(err)
	}
	if _, err := readProjectVerificationEnvelope("preview", strings.NewReader(strings.Replace(string(prior), `"request":{`, `"request":{"local_base":"",`, 1))); err == nil {
		t.Fatal("explicit empty local base accepted")
	}
	for _, base := range []string{"HEAD", "abcd", strings.Repeat("0", 40), strings.Repeat("A", 40)} {
		e.Request.LocalBase = base
		if _, err := readProjectVerificationEnvelope("preview", bytes.NewReader(projectVerificationTestBytes(t, e))); err == nil {
			t.Fatal("invalid local base accepted")
		}
	}
	e.Request.LocalBase = strings.Repeat("a", 40)
	if _, err := readProjectVerificationEnvelope("preview", bytes.NewReader(projectVerificationTestBytes(t, e))); err != nil {
		t.Fatal(err)
	}
	e.Phase = "run"
	e.Approval = &app.ProjectVerificationPairApproval{ReviewDigest: "sha256:" + strings.Repeat("4", 64), PlanDigest: "sha256:" + strings.Repeat("5", 64), Fingerprints: [2]string{"sha256:" + strings.Repeat("6", 64), "sha256:" + strings.Repeat("7", 64)}}
	if _, err := readProjectVerificationEnvelope("run", bytes.NewReader(projectVerificationTestBytes(t, e))); err != nil {
		t.Fatal(err)
	}
}

// TestProjectVerificationStatusExplicitWireV1 verifies the new independent selection and rejects
// mixed approval/preparation, default identity, duplicate keys, and mismatched phase.
func TestProjectVerificationStatusExplicitWireV1(t *testing.T) {
	makeStatus := func() projectVerificationEnvelope {
		e := projectVerificationTestEnvelope()
		e.Phase = "status"
		e.Request = nil
		e.Status = &app.ProjectVerificationPairStatusRequest{LaunchID: "pair-example", ExpectedPlanDigest: "sha256:" + strings.Repeat("5", 64)}
		return e
	}
	e := makeStatus()
	if _, err := readProjectVerificationEnvelope("status", bytes.NewReader(projectVerificationTestBytes(t, e))); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		change func(*projectVerificationEnvelope)
	}{
		{"missing selection", func(e *projectVerificationEnvelope) { e.Status = nil }},
		{"missing launch", func(e *projectVerificationEnvelope) { e.Status.LaunchID = "" }},
		{"missing plan digest", func(e *projectVerificationEnvelope) { e.Status.ExpectedPlanDigest = "" }},
		{"mixed approval", func(e *projectVerificationEnvelope) { e.Approval = &app.ProjectVerificationPairApproval{} }},
		{"mixed request", func(e *projectVerificationEnvelope) { e.Request = projectVerificationTestEnvelope().Request }},
		{"mixed review", func(e *projectVerificationEnvelope) { e.Review = &app.ProjectVerificationPairReviewRequest{} }},
		{"mixed local", func(e *projectVerificationEnvelope) { e.LocalCreate = &projectVerificationLocalCreate{} }},
		{"wrong phase", func(e *projectVerificationEnvelope) { e.Phase = "review" }},
		{"wrong explicit config", func(e *projectVerificationEnvelope) { e.ConfigFingerprint = "sha256:" + strings.Repeat("6", 64) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := makeStatus()
			tc.change(&e)
			if _, err := readProjectVerificationEnvelope("status", bytes.NewReader(projectVerificationTestBytes(t, e))); err == nil {
				t.Fatal("unsafe status wire accepted")
			}
		})
	}
	// New optional status field must never enter other phase routes.
	preview := projectVerificationTestEnvelope()
	preview.Status = e.Status
	if _, err := readProjectVerificationEnvelope("preview", bytes.NewReader(projectVerificationTestBytes(t, preview))); err == nil {
		t.Fatal("mixed status on preview accepted")
	}
	local := makeStatus()
	local.Phase = "local-create"
	local.LocalCreate = &projectVerificationLocalCreate{LocalBase: strings.Repeat("a", 40), Goal: "synthetic", Criterion: contract.AcceptanceCriterion{ID: "check", Statement: "synthetic", Required: true, Checks: []string{"check-a", "check-b"}}}
	if _, err := readProjectVerificationEnvelope("local-create", bytes.NewReader(projectVerificationTestBytes(t, local))); err == nil {
		t.Fatal("status selection entered local preparation")
	}
	raw := string(projectVerificationTestBytes(t, makeStatus()))
	for _, bad := range []string{
		strings.Replace(raw, `"status":{`, `"status":{"launch_id":"duplicate",`, 1),
		strings.Replace(raw, `"status":{`, `"status":{"approval":{},`, 1),
		strings.Replace(raw, `"expected_plan_digest":`, `"expectedPlanDigest":`, 1),
	} {
		if _, err := readProjectVerificationEnvelope("status", strings.NewReader(bad)); err == nil {
			t.Fatal("noncanonical status accepted")
		}
	}
}

func TestProjectVerificationStatusRejectsExtraFlagsV1(t *testing.T) {
	for _, tail := range [][]string{{"status"}, {"status", "--stdin", "--force"}, {"status", "--config", "outside"}, {"status", "--stdin=true"}} {
		var out, stderr bytes.Buffer
		args := append([]string{"workflow", "project-verify"}, tail...)
		if code := Run(context.Background(), args, &out, &stderr); code != ExitUsage || out.Len() != 0 || !strings.Contains(stderr.String(), "project-verify") || strings.Contains(stderr.String(), "outside") {
			t.Fatalf("unsafe status invocation: %v", tail)
		}
	}
}
