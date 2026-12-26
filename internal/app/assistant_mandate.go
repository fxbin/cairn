// [INPUT]: 只读委托、有限检查窗口、明确来源和工作区身份。
// [OUTPUT]: 可冷读的委托修订、限额、逐次摘要与仅在变化时发出的简报。
// [POS]: 前后台共用锁内检查及授权代次。无模型、系统定时任务或外部通知。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/personal"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/runtime/lock"
)

// AssistantMandateSpec 不包含写入权。目标身份在创建时绑定。
type AssistantMandateSpec = personal.MandateSpec

// MandateView 分开呈现最后一次结果和当前有效性，避免把过期观察显示为正常。
type MandateView struct {
	personal.Mandate
	Phase      string          `json:"phase"`
	Assessment string          `json:"assessment"`
	Checked    bool            `json:"checked"`
	Change     *AssistantBrief `json:"change,omitempty"`
}

// mandateView 未到下次检查时可沿用最近结论。其他状态明确标记未知。
func mandateView(m personal.Mandate, now time.Time) MandateView {
	v := MandateView{Mandate: m, Phase: m.Phase(now), Assessment: personal.Unknown}
	if v.Phase == "waiting" && len(m.History) > 0 {
		v.Assessment = m.History[len(m.History)-1].Status
	}
	return v
}

// CreateMandate 只授予期限内核对列明来源的权限。不会启动值守或访问模型。
func (service Service) CreateMandate(ctx context.Context, state, workspace string, spec AssistantMandateSpec) (MandateView, error) {
	d, err := organizer()
	if err != nil {
		return MandateView{}, err
	}
	if err = agendaSources(d, spec.Sources); err != nil {
		return MandateView{}, err
	}
	if (workspace == "") != (spec.GoalID == "") || spec.WorkspaceHash != "" {
		return MandateView{}, errors.New("明确选择工作区和目标编号")
	}
	if workspace != "" {
		view, err := service.GetTask(ctx, TaskScope{Workspace: workspace, StateDir: state, Config: config.Defaults()}, TaskID(spec.GoalID))
		if err != nil {
			return MandateView{}, err
		}
		spec.WorkspaceHash = view.WorkspaceHash
	}
	m, err := personal.NewMandate(spec, d.Fingerprint(), time.Now())
	if err != nil {
		return MandateView{}, err
	}
	name := m.ID + ".json"
	err = withAssistantState(state, name, true, func(root *os.Root) error {
		if _, err := root.Lstat(name); !errors.Is(err, os.ErrNotExist) {
			return ErrStateCorrupt
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		return saveCheckpoint(root, name, m)
	})
	return mandateView(m, m.Created), err
}

// MandateCommand 在同一独占锁内检查权限、时间、剩余次数与最新状态。
type MandateCommand struct {
	StateDir  string
	Workspace string
	ID        string
	Action    string
	Revision  uint64
	control   uint64
}

// RunMandate 执行一次控制或条件检查。只读状态不会消耗预算。
func (service Service) RunMandate(ctx context.Context, cmd MandateCommand) (MandateView, error) {
	return service.runMandate(ctx, cmd, time.Now)
}

// runMandate 取得锁之后才读取时钟。检查期间不允许另一进程提交撤销。
func (service Service) runMandate(ctx context.Context, cmd MandateCommand, clock func() time.Time) (view MandateView, err error) {
	if !personal.ValidMandateID(cmd.ID) {
		return view, errors.New("invalid mandate id")
	}
	name := cmd.ID + ".json"
	err = withAssistantState(cmd.StateDir, name, cmd.Action != "status", func(root *os.Root) error {
		m, err := loadCheckpoint[personal.Mandate](root, name)
		if err != nil {
			return err
		}
		if m.ID != cmd.ID || m.Validate() != nil {
			return ErrStateCorrupt
		}
		now := clock()
		view = mandateView(m, now)
		if err = ctx.Err(); err != nil {
			return err
		}
		switch cmd.Action {
		case "status":
			return nil
		case "pause", "resume", "revoke":
			if err = m.Change(cmd.Action, cmd.Revision, now); err != nil {
				return err
			}
			view = mandateView(m, now)
		case "tick":
			if cmd.control != 0 && cmd.control != mandateControl(m) {
				return errMandateChanged
			}
			if view.Phase != "due" {
				return nil
			}
			d, err := organizer()
			if err != nil || d.Fingerprint() != m.AgentDigest {
				return ErrConfigDrift
			}
			if err = checkMandateWorkspace(cmd, m); err != nil {
				return err
			}
			b, err := service.briefAt(ctx, BriefScope{StateDir: cmd.StateDir, Workspace: cmd.Workspace, GoalID: m.Spec.GoalID, Sources: m.Spec.Sources}, d, now)
			if err != nil {
				return err
			}
			if err = m.Observe(b); err != nil {
				return err
			}
			view = mandateView(m, now)
			view.Checked = true
			view.Assessment = b.Status
			if m.History[len(m.History)-1].Changed {
				view.Change = &b
			}
		default:
			return errors.New("invalid mandate action")
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		return saveCheckpoint(root, name, m)
	})
	return view, err
}

// ListMandates 只投影已有检查点，不读取任何个人资料。
func (service Service) ListMandates(ctx context.Context, state string) ([]MandateView, error) {
	dir, err := assistantRoot(state)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return []MandateView{}, nil
	}
	if err != nil {
		return nil, err
	}
	views := []MandateView{}
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || !personal.ValidMandateID(id) {
			continue
		}
		v, err := service.RunMandate(ctx, MandateCommand{ID: id, StateDir: state, Action: "status"})
		if err != nil {
			return nil, err
		}
		views = append(views, v)
	}
	return views, nil
}

// WatchMandate 仅在前台限时运行。每次复核授权，检查之间释放锁。没有变化时静默等待。用户控制导致的停止正常退出。
func (service Service) WatchMandate(ctx context.Context, cmd MandateCommand, duration time.Duration, emit func(MandateView) error) error {
	const maxWatch = 24 * time.Hour
	if duration <= 0 || duration > maxWatch || emit == nil {
		return errors.New("值守时长应在 0 到 24 小时之间")
	}
	err := service.watchMandate(ctx, cmd, duration, emit)
	if errors.Is(err, errMandateChanged) {
		return ctx.Err()
	}
	return err
}

// watchMandate 复用同一检查路径。等待期间定期复核撤销，锁竞争不消耗次数。
func (service Service) watchMandate(ctx context.Context, cmd MandateCommand, duration time.Duration, emit func(MandateView) error) error {
	watch, cancel := context.WithTimeout(ctx, duration)
	defer cancel()
	cmd.Action = "tick"
	for {
		if watch.Err() != nil {
			return ctx.Err()
		}
		v, err := service.RunMandate(watch, cmd)
		if errors.Is(err, lock.ErrHeld) {
			select {
			case <-watch.Done():
				return ctx.Err()
			case <-time.After(time.Second):
				continue
			}
		}
		if err != nil {
			return err
		}
		if cmd.control == 0 {
			cmd.control = mandateControl(v.Mandate)
		}
		if v.Change != nil {
			if err = emit(v); err != nil {
				return err
			}
		}
		if v.Phase != "waiting" {
			return nil
		}
		wait := min(time.Until(v.Next), time.Until(v.Spec.Until), time.Second)
		select {
		case <-watch.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
	}
}
