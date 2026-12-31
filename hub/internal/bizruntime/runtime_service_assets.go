package bizruntime

import (
	"context"
	"fmt"
	"strings"

	"github.com/cfj1996/fde-studio/hub/pkg/engine"
)

// QueryValueSet executes a tenant- and employee-isolated value_set lookup (search, tree_lazy, cascader, or ID resolution).
func (s *RuntimeService) QueryValueSet(
	ctx context.Context,
	tenantID, fdeUserID, packID, valueSetID string,
	query engine.ValueSetQuery,
) (*engine.ValueSetPage, error) {
	if anyBlank(packID, valueSetID) {
		return nil, fmt.Errorf("%w: pack_id and value_set_id are required", ErrInvalidInput)
	}
	exec, _, envCfg, err := s.buildExecutorForUser(ctx, tenantID, fdeUserID, packID)
	if err != nil {
		return nil, err
	}
	principal, _, err := s.fetchPrincipalWithPerms(ctx, exec, tenantID, fdeUserID, packID, "", policyEpochFromContext(ctx, 0))
	if err != nil {
		return nil, err
	}
	envParams := mergeEnvParams(envCfg.ContextDefaults, nil)
	page, err := exec.ValueSets().Query(ctx, principal, strings.TrimSpace(valueSetID), query, envParams)
	if err != nil {
		if strings.Contains(err.Error(), "unknown value_set") {
			return nil, fmt.Errorf("%w: value_set %q", ErrNotFound, valueSetID)
		}
		return nil, s.interceptAuthErr(ctx, tenantID, fdeUserID, packID, err)
	}
	return page, nil
}

// UploadAsset streams a validated binary upload through a declared pack upload_channel under tenant/user isolation.
func (s *RuntimeService) UploadAsset(
	ctx context.Context,
	tenantID, fdeUserID, packID, channelID, filename string,
	data []byte,
) (*engine.UploadedAsset, error) {
	if anyBlank(packID, channelID) || len(data) == 0 {
		return nil, fmt.Errorf("%w: pack_id, channel_id, and non-empty file are required", ErrInvalidInput)
	}
	exec, _, envCfg, err := s.buildExecutorForUser(ctx, tenantID, fdeUserID, packID)
	if err != nil {
		return nil, err
	}
	principal, _, err := s.fetchPrincipalWithPerms(ctx, exec, tenantID, fdeUserID, packID, "", policyEpochFromContext(ctx, 0))
	if err != nil {
		return nil, err
	}
	envParams := mergeEnvParams(envCfg.ContextDefaults, nil)
	asset, err := exec.Requests().UploadAsset(ctx, principal, strings.TrimSpace(channelID), engine.UploadInput{
		Filename: filename,
		Data:     data,
	}, envParams)
	if err != nil {
		low := strings.ToLower(err.Error())
		if strings.Contains(low, "unknown upload_channel") {
			return nil, fmt.Errorf("%w: upload_channel %q", ErrNotFound, channelID)
		}
		if strings.Contains(low, "rejected detected mime") || strings.Contains(low, "exceeds") || strings.Contains(low, "empty") {
			return nil, fmt.Errorf("%w: %v", ErrInvalidInput, err)
		}
		if strings.Contains(low, "kill-switch") {
			return nil, fmt.Errorf("%w: %v", ErrOperationBlocked, err)
		}
		return nil, s.interceptAuthErr(ctx, tenantID, fdeUserID, packID, err)
	}
	return asset, nil
}
