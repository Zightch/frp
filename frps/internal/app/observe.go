package app

import "github.com/zightch/frp/frps/pkg/observe"

func (a *App) ObserveState() observe.ObservedState {
	if a == nil {
		return observe.ObservedState{}
	}

	var state observe.ObservedState
	if a.control != nil {
		state.Server = a.control.ObserveState()
		state.App.ControlListenerOpen = state.Server.ControlListenerOpen
	}
	if a.api != nil {
		state.App.ManagementAPIVisible = a.api.Visible()
	}
	if a.network != nil {
		snapshotState := a.network.ObserveState()
		state.Snapshot = &snapshotState
	}
	return state
}
