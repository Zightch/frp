package groupconfig

import (
	"context"

	"github.com/zightch/frp/frps/internal/api/httpx"
	"github.com/zightch/frp/frps/internal/storage"
	"github.com/zightch/frp/frps/internal/system/network"
)

const (
	ProxyGroupStatusEnabled  = "启用"
	ProxyGroupStatusDisabled = "禁用"
	ProxyGroupStatusAbnormal = "异常"

	ProxyGroupStatusReasonMissingLocalIP = "已配置 IP 当前不存在于本机"

	TunnelStatusEnabled  = "启用"
	TunnelStatusDisabled = "禁用"
	TunnelStatusAbnormal = "异常"
)

// proxyGroupStatusReasonSnapshotUnavailable 仅用于包内状态推导，不对外导出。
const proxyGroupStatusReasonSnapshotUnavailable = "本机 IP 列表暂不可用"

// BindingCleaner 负责清理限速策略绑定，由 ratepolicy 一侧实现。
// 调用方必须传入当前事务，以保证级联清理与业务删除处于同一事务。
type BindingCleaner interface {
	DeleteBindingsByTunnelIDs(ctx context.Context, tx *storage.Tx, tunnelIDs []int64) error
	DeleteBindingsByGroupID(ctx context.Context, tx *storage.Tx, groupID int64) error
}

// BindingChecker 查询隧道是否仍被限速策略绑定，由 ratepolicy 一侧实现。
type BindingChecker interface {
	HasTunnelBindings(ctx context.Context, conn storage.Conn, tunnelID int64) (bool, error)
}

type Options struct {
	Store            *storage.SQL
	Network          network.SnapshotReader
	RuntimeRefresher httpx.GroupRuntimeRefresher
	RuntimeStatus    httpx.TunnelRuntimeStatusReader
	BindingCleaner   BindingCleaner
	BindingChecker   BindingChecker
}

type Service struct {
	store          *storage.SQL
	network        network.SnapshotReader
	refresher      httpx.GroupRuntimeRefresher
	runtime        httpx.TunnelRuntimeStatusReader
	bindingCleaner BindingCleaner
	bindingChecker BindingChecker
}

type ProxyGroupView struct {
	ID           int64  `json:"id"`
	Name         string `json:"name"`
	ClientID     string `json:"client_id"`
	EffectiveIP  string `json:"effective_ip"`
	Enabled      bool   `json:"enabled"`
	Status       string `json:"status"`
	StatusReason string `json:"status_reason,omitempty"`
	CreatedAt    string `json:"created_at"`
	UpdatedAt    string `json:"updated_at"`
}

type TunnelView struct {
	MaxUDPSessions uint32 `json:"max_udp_sessions,omitempty"`
	ID             int64  `json:"id"`
	GroupID        int64  `json:"group_id"`
	GroupName      string `json:"group_name"`
	Name           string `json:"name"`
	Protocol       string `json:"protocol"`
	RemoteType     string `json:"remote_type"`
	RemoteStart    int64  `json:"remote_start"`
	RemoteEnd      int64  `json:"remote_end"`
	LocalHost      string `json:"local_host"`
	LocalStart     int64  `json:"local_start"`
	LocalEnd       int64  `json:"local_end"`
	Enabled        bool   `json:"enabled"`
	Status         string `json:"status"`
	StatusReason   string `json:"status_reason,omitempty"`
	CreatedAt      string `json:"created_at"`
	UpdatedAt      string `json:"updated_at"`

	GroupEffectiveIP string `json:"-"`
	GroupEnabled     bool   `json:"-"`
}

type ProxyGroupCreateRequest struct {
	Name        string `json:"name"`
	EffectiveIP string `json:"effective_ip"`
	Enabled     *bool  `json:"enabled"`
}

type ProxyGroupPatchRequest struct {
	Name        *string `json:"name"`
	EffectiveIP *string `json:"effective_ip"`
	Enabled     *bool   `json:"enabled"`
}

type TunnelRequest struct {
	MaxUDPSessions *uint32 `json:"max_udp_sessions"`
	GroupID        int64   `json:"group_id"`
	Name           string  `json:"name"`
	Protocol       string  `json:"protocol"`
	RemoteType     string  `json:"remote_type"`
	RemoteStart    int64   `json:"remote_start"`
	RemoteEnd      int64   `json:"remote_end"`
	LocalHost      string  `json:"local_host"`
	LocalStart     int64   `json:"local_start"`
	LocalEnd       int64   `json:"local_end"`
	Enabled        *bool   `json:"enabled"`
}

type LocalIPView struct {
	Addr     string `json:"addr"`
	Family   string `json:"family"`
	Standard string `json:"standard"`
}

type normalizedProxyGroup struct {
	Name        string
	EffectiveIP string
	Enabled     bool
}

type normalizedTunnel struct {
	GroupID     int64
	Name        string
	Protocol    string
	RemoteType  string
	RemoteStart int64
	RemoteEnd   int64
	LocalHost   string
	LocalStart  int64
	LocalEnd    int64
	Enabled     bool
}
