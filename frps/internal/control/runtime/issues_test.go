package runtime

import (
	"testing"

	"github.com/zightch/frp/frps/pkg/protocol"
)

func TestIssueStoreNilAndEmptySnapshot(t *testing.T) {
	var nilStore *IssueStore
	if reasons := nilStore.SnapshotReasons(); reasons != nil {
		t.Fatalf("nil store 应返回 nil, 实际 %#v", reasons)
	}

	store := NewIssueStore()
	if reasons := store.SnapshotReasons(); reasons != nil {
		t.Fatalf("空 store 应返回 nil, 实际 %#v", reasons)
	}

	// nil receiver 上的写入与清理不应 panic。
	nilStore.Record(1, "boom")
	nilStore.RecordForConfig(1, 2, "boom")
	nilStore.ClearTunnels([]protocol.TunnelEntry{{TunnelID: 1}})
	nilStore.ClearUnknown(map[int64]struct{}{1: {}})
}

func TestIssueStoreRecordTrimsAndClears(t *testing.T) {
	store := NewIssueStore()
	store.Record(1, "  bind failed  ")

	reasons := store.SnapshotReasons()
	if reasons[1] != "bind failed" {
		t.Fatalf("原因应去掉首尾空白, 实际 %q", reasons[1])
	}

	store.Record(1, "   ")
	if reasons := store.SnapshotReasons(); reasons != nil {
		t.Fatalf("空原因应删除记录, 实际 %#v", reasons)
	}

	store.Record(0, "ignored")
	if reasons := store.SnapshotReasons(); reasons != nil {
		t.Fatalf("tunnelID 0 不应记录, 实际 %#v", reasons)
	}
}

func TestIssueStoreVersionPreventsStaleOverwrite(t *testing.T) {
	store := NewIssueStore()
	store.RecordForConfig(1, 5, "newer")
	store.RecordForConfig(1, 4, "older")
	if got := store.SnapshotReasons()[1]; got != "newer" {
		t.Fatalf("旧版本写入不应覆盖新版本, 实际 %q", got)
	}

	store.RecordForConfig(1, 5, "same-version")
	if got := store.SnapshotReasons()[1]; got != "same-version" {
		t.Fatalf("相同版本应允许覆盖, 实际 %q", got)
	}

	store.RecordForConfig(1, 6, "  ")
	if reasons := store.SnapshotReasons(); reasons != nil {
		t.Fatalf("新版本空原因应清除记录, 实际 %#v", reasons)
	}
}

func TestIssueStoreClearTunnels(t *testing.T) {
	store := NewIssueStore()
	store.Record(1, "one")
	store.Record(2, "two")
	store.Record(3, "three")

	store.ClearTunnels([]protocol.TunnelEntry{{TunnelID: 1}, {TunnelID: 2}})
	reasons := store.SnapshotReasons()
	if len(reasons) != 1 || reasons[3] != "three" {
		t.Fatalf("应只保留未被清理的隧道问题, 实际 %#v", reasons)
	}

	// 空列表不应误删任何记录。
	store.ClearTunnels(nil)
	if len(store.SnapshotReasons()) != 1 {
		t.Fatalf("空清理列表不应改变记录: %#v", store.SnapshotReasons())
	}
}

func TestIssueStoreClearUnknown(t *testing.T) {
	store := NewIssueStore()
	store.Record(1, "one")
	store.Record(2, "two")

	store.ClearUnknown(map[int64]struct{}{1: {}})
	reasons := store.SnapshotReasons()
	if len(reasons) != 1 || reasons[1] != "one" {
		t.Fatalf("应清除不在已知集合中的问题, 实际 %#v", reasons)
	}

	store.ClearUnknown(map[int64]struct{}{})
	if reasons := store.SnapshotReasons(); reasons != nil {
		t.Fatalf("空已知集合应清除全部问题, 实际 %#v", reasons)
	}
}
