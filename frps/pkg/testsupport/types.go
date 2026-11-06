package testsupport

import "github.com/zightch/frp/frps/pkg/observe"

// 观测状态本身是生产代码的对外投影（各层 ObserveState 返回值），因此类型定义收敛在
// frps/pkg/observe；本包只保留断言辅助与别名，避免测试代码大范围改签名。

type RecoveryMode = observe.RecoveryMode

const (
	RecoveryModeUnknown            = observe.RecoveryModeUnknown
	RecoveryModeRunning            = observe.RecoveryModeRunning
	RecoveryModePendingFullConfig  = observe.RecoveryModePendingFullConfig
	RecoveryModePendingEmptyConfig = observe.RecoveryModePendingEmptyConfig
	RecoveryModeEmptyConfig        = observe.RecoveryModeEmptyConfig
	RecoveryModeListenerRecovery   = observe.RecoveryModeListenerRecovery
	RecoveryModeReconnect          = observe.RecoveryModeReconnect
	RecoveryModeReplaced           = observe.RecoveryModeReplaced
)

type AppObservedState = observe.AppObservedState
type PendingConfigObservedState = observe.PendingConfigObservedState
type SessionObservedState = observe.SessionObservedState
type TunnelObservedState = observe.TunnelObservedState
type AttachedListenerObservedState = observe.AttachedListenerObservedState
type MissingListenerObservedState = observe.MissingListenerObservedState
type ConnectionObservedState = observe.ConnectionObservedState
type ServerObservedState = observe.ServerObservedState
type ReloadSummaryObservedState = observe.ReloadSummaryObservedState
type ClientObservedState = observe.ClientObservedState
type SnapshotObservedState = observe.SnapshotObservedState
type ListenerOccupancyObservedState = observe.ListenerOccupancyObservedState
type ListenerHandleObservedState = observe.ListenerHandleObservedState
type ListenerCallObservedState = observe.ListenerCallObservedState
type ListenerWorldObservedState = observe.ListenerWorldObservedState

type FrameDirection = observe.FrameDirection

const (
	FrameDirectionClientToServer = observe.FrameDirectionClientToServer
	FrameDirectionServerToClient = observe.FrameDirectionServerToClient
)

type TransportConnState = observe.TransportConnState

const (
	TransportConnStateOpen        = observe.TransportConnStateOpen
	TransportConnStateReadClosed  = observe.TransportConnStateReadClosed
	TransportConnStateWriteClosed = observe.TransportConnStateWriteClosed
	TransportConnStateClosed      = observe.TransportConnStateClosed
)

type FrameAction = observe.FrameAction

const (
	FrameActionDeliver   = observe.FrameActionDeliver
	FrameActionDelay     = observe.FrameActionDelay
	FrameActionDrop      = observe.FrameActionDrop
	FrameActionDuplicate = observe.FrameActionDuplicate
	FrameActionError     = observe.FrameActionError
)

type FrameObservedState = observe.FrameObservedState
type TransportConnObservedState = observe.TransportConnObservedState
type TransportObservedState = observe.TransportObservedState
type ObservedState = observe.ObservedState

type InvariantCheckInput struct {
	Before *ObservedState
	After  *ObservedState
}

type InvariantViolation struct {
	Rule     string
	Summary  string
	Expected string
	Actual   string
	Fields   []string
}
