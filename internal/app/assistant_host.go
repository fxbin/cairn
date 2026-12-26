// [INPUT]: 用户选择的委托编号、原工作区和所见修订。
// [OUTPUT]: 单次独占值守、可冷读的启动与停止回执及瞬时锁观察。
// [POS]: 进程只推进已有只读检查。中断后须显式重启，不补派历史工作。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/fxbin/cairn/internal/capabilities/personal"
	"github.com/fxbin/cairn/internal/config"
	"github.com/fxbin/cairn/internal/domain"
)

var errMandateChanged = errors.New("委托授权已调整，原值守结束")

// MandateHost 只描述本次宿主，不保存个人正文。持锁不表示检查已成功。
type MandateHost struct {
	ID       string    `json:"id"`
	Session  string    `json:"session,omitempty"`
	State    string    `json:"state"`
	Revision uint64    `json:"revision,omitempty"`
	Started  time.Time `json:"started_at,omitzero"`
	Stopped  time.Time `json:"stopped_at,omitzero"`
}

// mandateControl 每次检查同时增加修订和历史长度。只有控制操作改变差值。
func mandateControl(m personal.Mandate) uint64 { return m.Revision - uint64(len(m.History)) }

// checkMandateWorkspace 拒绝缺少原目标或工作区身份漂移。
func checkMandateWorkspace(cmd MandateCommand, m personal.Mandate) error {
	if m.Spec.GoalID == "" {
		return nil
	}
	if cmd.Workspace == "" {
		return errors.New("目标委托需要原 --workspace")
	}
	hash, err := WorkspaceHash(cmd.Workspace, config.Defaults())
	if err != nil || hash != m.Spec.WorkspaceHash {
		return ErrConfigDrift
	}
	return nil
}

// HostStatus 只查看已有文件。未写关闭回执且无锁时报告中断，禁止 PID 推断。
func (service Service) HostStatus(ctx context.Context, state, id string) (MandateHost, error) {
	if !personal.ValidMandateID(id) {
		return MandateHost{}, errors.New("invalid mandate id")
	}
	name := "host-" + id + ".json"
	host := MandateHost{ID: id, State: "not_started"}
	err := withAssistantState(state, name, false, func(root *os.Root) error {
		current, err := loadCheckpoint[MandateHost](root, name)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if current.ID != id || current.Session == "" || current.Revision == 0 || current.Started.IsZero() {
			return ErrStateCorrupt
		}
		host = current
		if host.State == "leased" {
			held, err := mandateHeld(filepath.Join(root.Name(), name+".lock"))
			if err != nil {
				return err
			}
			if !held {
				host.State = "interrupted"
			}
		}
		return ctx.Err()
	})
	return host, err
}

// ServeMandate 核验原修订后才发布就绪。暂停后立即恢复也会使旧宿主退出。
func (service Service) ServeMandate(ctx context.Context, cmd MandateCommand, ready func(MandateHost) error) error {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		return errors.New("当前平台不支持后台值守")
	}
	if !personal.ValidMandateID(cmd.ID) || cmd.Revision == 0 || ready == nil {
		return errors.New("需要明确委托和所见修订")
	}
	cmd.Action = "status"
	if _, err := service.RunMandate(ctx, cmd); err != nil {
		return err
	}
	name := "host-" + cmd.ID + ".json"
	return withAssistantState(cmd.StateDir, name, true, func(root *os.Root) error {
		current, err := service.RunMandate(ctx, cmd)
		if err != nil {
			return err
		}
		if current.Revision != cmd.Revision || (current.Phase != "due" && current.Phase != "waiting") {
			return errors.New("请核对委托修订、状态和检查额度")
		}
		if err = checkMandateWorkspace(cmd, current.Mandate); err != nil {
			return err
		}
		if current.Spec.GoalID == "" && cmd.Workspace != "" {
			return errors.New("无目标的委托不接受工作区")
		}
		old, err := loadCheckpoint[MandateHost](root, name)
		if err == nil && old.ID != cmd.ID {
			return ErrStateCorrupt
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		host := MandateHost{ID: cmd.ID, Session: domain.NewID("watch"), State: "leased", Revision: cmd.Revision, Started: time.Now().UTC()}
		if err = saveCheckpoint(root, name, host); err != nil {
			return err
		}
		cmd.control = mandateControl(current.Mandate)
		if err = ready(host); err == nil {
			err = service.watchMandate(ctx, cmd, time.Until(current.Spec.Until), func(MandateView) error { return nil })
		}
		host.Stopped = time.Now().UTC()
		switch {
		case errors.Is(err, errMandateChanged):
			host.State = "control_changed"
			err = nil
		case errors.Is(err, context.Canceled):
			host.State = "interrupted"
		case err != nil:
			host.State = "failed"
		default:
			host.State = "finished"
		}
		return errors.Join(err, saveCheckpoint(root, name, host))
	})
}
