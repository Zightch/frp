package runtime

import (
	"errors"
	"syscall"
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
	nilStore.RecordForConfig(1, 2, "boom", RuntimeIssueKindBindError)
	nilStore.ClearTunnels([]protocol.TunnelEntry{{TunnelID: 1}})
	nilStore.ClearUnknown(map[int64]struct{}{1: {}})
}

func TestIssueStoreVersionPreventsStaleOverwrite(t *testing.T) {
	store := NewIssueStore()
	store.RecordForConfig(1, 5, "newer", RuntimeIssueKindBindError)
	store.RecordForConfig(1, 4, "older", RuntimeIssueKindBindError)
	if got := store.SnapshotReasons()[1]; got != "newer" {
		t.Fatalf("旧版本写入不应覆盖新版本, 实际 %q", got)
	}

	store.RecordForConfig(1, 5, "same-version", RuntimeIssueKindBindError)
	if got := store.SnapshotReasons()[1]; got != "same-version" {
		t.Fatalf("相同版本应允许覆盖, 实际 %q", got)
	}

	store.RecordForConfig(1, 6, "  ", RuntimeIssueKindNone)
	if reasons := store.SnapshotReasons(); reasons != nil {
		t.Fatalf("新版本空原因应清除记录, 实际 %#v", reasons)
	}
}

func TestIssueStoreClearTunnels(t *testing.T) {
	store := NewIssueStore()
	store.RecordForConfig(1, 1, "one", RuntimeIssueKindBindError)
	store.RecordForConfig(2, 1, "two", RuntimeIssueKindBindError)
	store.RecordForConfig(3, 1, "three", RuntimeIssueKindBindError)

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
	store.RecordForConfig(1, 1, "one", RuntimeIssueKindBindError)
	store.RecordForConfig(2, 1, "two", RuntimeIssueKindBindError)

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

func TestIssueStoreSnapshotKeepsStructuredKind(t *testing.T) {
	store := NewIssueStore()
	store.RecordForConfig(7, 3, `TCP 监听 127.0.0.1:10001 端口冲突，无法启动`, RuntimeIssueKindBindConflict)

	issue := store.Snapshot()[7]
	if issue.Kind != RuntimeIssueKindBindConflict || issue.Reason == "" {
		t.Fatalf("问题快照应同时保留文案与结构化分类, 实际 %#v", issue)
	}

	// 旧版本写入不能覆盖已记录的结构化分类。
	store.RecordForConfig(7, 2, "older", RuntimeIssueKindBindError)
	if got := store.Snapshot()[7].Kind; got != RuntimeIssueKindBindConflict {
		t.Fatalf("旧版本不应覆盖新版本分类, 实际 %q", got)
	}

	// 仅按文案无法判定分类，必须显式传入；这里验证文案不会被用来反推。
	store.RecordForConfig(8, 1, "端口冲突: bind tcp 10002", RuntimeIssueKindBindError)
	if got := store.Snapshot()[8].Kind; got != RuntimeIssueKindBindError {
		t.Fatalf("记录的分类不应被文案改写, 实际 %q", got)
	}
}

func TestIssueKindForErrorUsesStructuredEvidence(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want RuntimeIssueKind
	}{
		{name: "空错误", err: nil, want: RuntimeIssueKindNone},
		{name: "端口占用", err: syscall.EADDRINUSE, want: RuntimeIssueKindBindConflict},
		{name: "仅文案含端口冲突", err: errors.New("端口冲突: bind tcp 10001"), want: RuntimeIssueKindBindError},
		{
			name: "生效 IP 无效",
			err:  &GroupEffectiveIPStartError{Kind: GroupEffectiveIPStartErrorInvalid, Cause: errors.New("bad")},
			want: RuntimeIssueKindEffectiveIPInvalid,
		},
		{
			name: "生效 IP 非本机",
			err:  &GroupEffectiveIPStartError{Kind: GroupEffectiveIPStartErrorNotLocal},
			want: RuntimeIssueKindEffectiveIPNotLocal,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := IssueKindForError(tc.err); got != tc.want {
				t.Fatalf("IssueKindForError(%v) = %q, want %q", tc.err, got, tc.want)
			}
		})
	}
}
