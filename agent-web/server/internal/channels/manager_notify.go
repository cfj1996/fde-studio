package channels

import (
	"context"
	"fmt"
	"strings"

	"github.com/cfj1996/fde-studio/agent-web/server/internal/automation"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/store"
)

// NotifyAutomationResult implements automation.ResultNotifier, pushing Cloud Automation Triage
// findings proactively over connected two-way IM long-connection channels.
func (m *Manager) NotifyAutomationResult(ctx context.Context, n automation.AutomationNotification) error {
	if n.Automation == nil {
		return fmt.Errorf("%w: automation notification missing automation", ErrInvalidChannelConfig)
	}
	targetType := n.Automation.NotifyChannel
	if targetType != "" {
		if err := ValidateLongConnChannelType(targetType); err != nil {
			return err
		}
	}

	drv := m.selectDriverForNotification(targetType)
	if drv == nil {
		if targetType == "" {
			return nil
		}
		return fmt.Errorf("%w: no connected %s driver available", ErrDriverNotConnected, targetType)
	}

	title := n.Automation.Name
	body := ""
	wsURL := ""
	if n.InboxItem != nil {
		if strings.TrimSpace(n.InboxItem.Title) != "" {
			title = n.InboxItem.Title
		}
		body = n.InboxItem.Summary
		wsURL = n.InboxItem.DeepLink
		if wsURL == "" && n.InboxItem.WorkspaceID != "" {
			wsURL = formatWorkspaceURL(m.webBaseURL, n.InboxItem.WorkspaceID)
		}
	}
	if body == "" && n.Run != nil {
		body = n.Run.Summary
	}
	if wsURL == "" && n.Run != nil && n.Run.WorkspaceID != "" {
		wsURL = formatWorkspaceURL(m.webBaseURL, n.Run.WorkspaceID)
	}

	return drv.SendProactiveBriefing(ctx, n.Automation.UserID, title, body, wsURL)
}

func (m *Manager) selectDriverForNotification(targetType store.IMChannelType) LongConnDriver {
	if targetType != "" {
		if drv, ok := m.GetDriverByType(targetType); ok {
			return drv
		}
		return nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, md := range m.drivers {
		if md.driver.Status().State == StateConnected {
			return md.driver
		}
	}
	return nil
}
