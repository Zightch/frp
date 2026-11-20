package framebuf

import (
	"bytes"
	"encoding/binary"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zightch/frp/frps/pkg/protocol"
	"github.com/zightch/frp/frps/pkg/transport"
)

// skipPoolIdentityUnderRace 跳过依赖 sync.Pool 内部身份的断言。
// race 模式下 sync.Pool.Put 会随机丢弃约 1/4 的条目，哨兵是否被回收不可控，
// 这类断言在 -race 下天然不稳定。
func skipPoolIdentityUnderRace(t *testing.T) {
	t.Helper()
	if raceEnabled {
		t.Skip("race 模式下 sync.Pool.Put 会随机丢弃条目，基于池内部身份的断言不稳定")
	}
}

// TestReadFrameOwnedBodyClassBoundaries 覆盖每个 body 档位的上下边界，
// 断言整帧容量是「档位 + HeaderLen」、body 子切片容量正好是档位。
func TestReadFrameOwnedBodyClassBoundaries(t *testing.T) {
	tests := []struct {
		name        string
		body        int
		wantBodyCap int
	}{
		{"64B 下边界", 0, 64},
		{"64B 上边界", 64, 64},
		{"65B 落入 256B 档", 65, 256},
		{"256B 上边界", 256, 256},
		{"257B 落入 1KiB 档", 257, 1024},
		{"1KiB 上边界", 1024, 1024},
		{"1025B 落入 2KiB 档", 1025, 2 * 1024},
		{"2KiB 上边界", 2 * 1024, 2 * 1024},
		{"2049B 落入 4KiB 档", 2049, 4 * 1024},
		{"4KiB 上边界", 4 * 1024, 4 * 1024},
		{"4097B 落入 8KiB 档", 4097, 8 * 1024},
		{"8KiB 上边界", 8 * 1024, 8 * 1024},
		{"8193B 落入 16KiB 档", 8193, 16 * 1024},
		{"16KiB 上边界", 16 * 1024, 16 * 1024},
		{"16385B 落入 32KiB 档", 16385, 32 * 1024},
		{"32KiB 上边界", 32 * 1024, 32 * 1024},
		{"32769B 落入 64KiB 档", 32769, 64 * 1024},
		{"64KiB 上边界", 64 * 1024, 64 * 1024},
		{"65537B 超出档位按实际长度分配", 64*1024 + 1, 64*1024 + 1},
	}

	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()

	errCh := make(chan error, 1)
	go func() {
		for _, tc := range tests {
			frame := make([]byte, tc.body+protocol.HeaderLen)
			for index := protocol.HeaderLen; index < len(frame); index++ {
				frame[index] = byte(index)
			}
			if err := transport.WriteFrame(client, frame, time.Second); err != nil {
				errCh <- err
				return
			}
		}
		errCh <- nil
	}()

	for _, tc := range tests {
		frame, release, err := ReadFrameOwned(server, time.Second)
		if err != nil {
			t.Fatalf("用例 %q: 读取帧失败: %v", tc.name, err)
		}
		if release == nil {
			t.Fatalf("用例 %q: release 为空", tc.name)
		}

		wantLen := tc.body + protocol.HeaderLen
		if len(frame) != wantLen {
			t.Fatalf("用例 %q: 整帧长度 = %d，期望 %d", tc.name, len(frame), wantLen)
		}
		wantCap := tc.wantBodyCap + protocol.HeaderLen
		if cap(frame) != wantCap {
			t.Fatalf("用例 %q: 整帧容量 = %d，期望档位 %d + HeaderLen %d", tc.name, cap(frame), tc.wantBodyCap, protocol.HeaderLen)
		}
		body := frame[protocol.HeaderLen:]
		if len(body) != tc.body {
			t.Fatalf("用例 %q: body 长度 = %d，期望 %d", tc.name, len(body), tc.body)
		}
		if cap(body) != tc.wantBodyCap {
			t.Fatalf("用例 %q: body 容量 = %d，期望档位 %d", tc.name, cap(body), tc.wantBodyCap)
		}

		wantFrame := make([]byte, wantLen)
		for index := protocol.HeaderLen; index < len(wantFrame); index++ {
			wantFrame[index] = byte(index)
		}
		if !bytes.Equal(frame, wantFrame) {
			t.Fatalf("用例 %q: 帧内容不匹配", tc.name)
		}

		release()
	}

	if err := <-errCh; err != nil {
		t.Fatalf("写入帧失败: %v", err)
	}
}

// TestReadFrameOwnedReleaseReturnsBufferToPool 用哨兵缓冲确认 release
// 恰好把整帧缓冲归还到对应档位池。
func TestReadFrameOwnedReleaseReturnsBufferToPool(t *testing.T) {
	skipPoolIdentityUnderRace(t)

	original := frameBuffers
	frameBuffers = newBufferPool()
	defer func() { frameBuffers = original }()

	const classIndex = 0
	sentinel := make([]byte, frameBodyClasses[classIndex]+protocol.HeaderLen)
	frameBuffers.pools[classIndex].Put(sentinel)

	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()

	frame := bytes.Repeat([]byte("x"), frameBodyClasses[classIndex]+protocol.HeaderLen)
	go func() {
		_ = transport.WriteFrame(client, frame, time.Second)
	}()

	_, release, err := ReadFrameOwned(server, time.Second)
	if err != nil {
		t.Fatalf("读取帧失败: %v", err)
	}
	release()

	returned := frameBuffers.pools[classIndex].Get().([]byte)
	if len(returned) == 0 || &returned[0] != &sentinel[0] {
		t.Fatal("release 未把缓冲归还到对应档位池")
	}
	frameBuffers.pools[classIndex].Put(returned)
}

// TestReadFrameOwnedReleaseCanBeCalledRepeatedly 验证重复调用 release 不会
// panic，且同一块缓冲不会被放回池两次，后续取到的两块缓冲底层数组不同。
func TestReadFrameOwnedReleaseCanBeCalledRepeatedly(t *testing.T) {
	original := frameBuffers
	frameBuffers = newBufferPool()
	defer func() { frameBuffers = original }()

	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()

	frame := bytes.Repeat([]byte("y"), frameBodyClasses[0]+protocol.HeaderLen)
	go func() {
		_ = transport.WriteFrame(client, frame, time.Second)
	}()

	_, release, err := ReadFrameOwned(server, time.Second)
	if err != nil {
		t.Fatalf("读取帧失败: %v", err)
	}

	func() {
		defer func() {
			if recovered := recover(); recovered != nil {
				t.Fatalf("重复调用 release 发生 panic: %v", recovered)
			}
		}()
		release()
		release()
	}()

	first := frameBuffers.pools[0].Get().([]byte)
	second := frameBuffers.pools[0].Get().([]byte)
	wantCap := frameBodyClasses[0] + protocol.HeaderLen
	if cap(first) != wantCap || cap(second) != wantCap {
		t.Fatalf("重复 release 后档位池容量被破坏: first=%d second=%d", cap(first), cap(second))
	}
	if &first[0] == &second[0] {
		t.Fatal("重复 release 把同一块缓冲放回了池，连续取到同一底层数组")
	}
	frameBuffers.pools[0].Put(first)
	frameBuffers.pools[0].Put(second)
}

// TestReadFrameOwnedInvalidLengthDoesNotTakeBuffer 验证超长长度前缀在分配前
// 就被拒绝：该路径不应触发任何缓冲分配。用 New 计数代替池内部身份断言，
// 在 race 与非 race 模式下都稳定。
func TestReadFrameOwnedInvalidLengthDoesNotTakeBuffer(t *testing.T) {
	original := frameBuffers
	frameBuffers = newBufferPool()
	defer func() { frameBuffers = original }()

	var allocations int64
	for index := range frameBuffers.pools {
		size := frameBodyClasses[index] + protocol.HeaderLen
		frameBuffers.pools[index].New = func() any {
			atomic.AddInt64(&allocations, 1)
			return make([]byte, size)
		}
	}

	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()

	go func() {
		var prefix [4]byte
		binary.LittleEndian.PutUint32(prefix[:], uint32(transport.MaxFramePayload))
		_, _ = client.Write(prefix[:])
	}()

	frame, release, err := ReadFrameOwned(server, time.Second)
	if err == nil {
		t.Fatal("期望超长长度前缀返回错误")
	}
	if frame != nil || release != nil {
		t.Fatalf("非法长度路径不应返回缓冲: frame=%v release=%v", frame, release != nil)
	}
	if got := atomic.LoadInt64(&allocations); got != 0 {
		t.Fatalf("非法长度路径分配了 %d 块缓冲", got)
	}
}

// TestReadFrameOwnedBodyReadErrorReturnsBuffer 验证 body 读取失败时已取出的
// 缓冲会被归还，不会随错误路径泄漏。
func TestReadFrameOwnedBodyReadErrorReturnsBuffer(t *testing.T) {
	skipPoolIdentityUnderRace(t)

	original := frameBuffers
	frameBuffers = newBufferPool()
	defer func() { frameBuffers = original }()

	sentinel := make([]byte, frameBodyClasses[0]+protocol.HeaderLen)
	frameBuffers.pools[0].Put(sentinel)

	client, server := net.Pipe()
	defer server.Close()

	frameLen := frameBodyClasses[0] + protocol.HeaderLen
	go func() {
		var prefix [4]byte
		binary.LittleEndian.PutUint32(prefix[:], uint32(frameLen-1))
		_, _ = client.Write(prefix[:])
		_, _ = client.Write([]byte{1, 2, 3})
		_ = client.Close()
	}()

	frame, release, err := ReadFrameOwned(server, time.Second)
	if err == nil {
		t.Fatal("期望 body 未读满时返回错误")
	}
	if frame != nil || release != nil {
		t.Fatalf("读取失败路径不应返回缓冲: frame=%v release=%v", frame, release != nil)
	}

	held := frameBuffers.pools[0].Get().([]byte)
	if len(held) == 0 || &held[0] != &sentinel[0] {
		t.Fatal("body 读取失败后缓冲未归还档位池")
	}
	frameBuffers.pools[0].Put(held)
}

func TestReadFrameOwnedSizesBufferToFrame(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()

	small := []byte("small-frame")
	full := make([]byte, 64*1024+protocol.HeaderLen)
	overflow := make([]byte, 64*1024+protocol.HeaderLen+1)
	errCh := make(chan error, 1)
	go func() {
		for _, frame := range [][]byte{small, full, overflow} {
			if err := transport.WriteFrame(client, frame, time.Second); err != nil {
				errCh <- err
				return
			}
		}
		errCh <- nil
	}()

	gotSmall, release, err := ReadFrameOwned(server, time.Second)
	if err != nil {
		t.Fatalf("read small frame: %v", err)
	}
	if !bytes.Equal(gotSmall, small) {
		t.Fatalf("unexpected small frame: %v", gotSmall)
	}
	// 小帧只占它所在 body 档位的缓冲，不按最大帧长取整。
	if classCap := cap(gotSmall); classCap >= 1024 {
		t.Fatalf("small frame took a %d-byte buffer", classCap)
	}
	release()

	gotFull, release, err := ReadFrameOwned(server, time.Second)
	if err != nil {
		t.Fatalf("read full frame: %v", err)
	}
	if len(gotFull) != len(full) {
		t.Fatalf("unexpected full frame length: %d", len(gotFull))
	}
	// 64 KiB body 落在最大档位，缓冲正好是档位加业务头。
	if classCap := cap(gotFull); classCap != 64*1024+protocol.HeaderLen {
		t.Fatalf("full frame buffer is %d bytes, want %d", classCap, 64*1024+protocol.HeaderLen)
	}
	release()

	// 超过当前业务 body 上限的帧按实际长度分配，不进入档位池。
	gotOverflow, release, err := ReadFrameOwned(server, time.Second)
	if err != nil {
		t.Fatalf("read overflow frame: %v", err)
	}
	if classCap := cap(gotOverflow); classCap != len(overflow) {
		t.Fatalf("overflow frame buffer is %d bytes, want %d", classCap, len(overflow))
	}
	release()

	if err := <-errCh; err != nil {
		t.Fatalf("write frames: %v", err)
	}
}

func TestReadFrameFromFallsBackForCustomFrameIO(t *testing.T) {
	payload := []byte("scripted-frame")
	frames := fakeFrameIO{payload: payload}

	got, release, err := ReadFrameFrom(frames, nil, 0, transport.FrameContext{})
	if err != nil {
		t.Fatalf("read frame from custom frame io: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("unexpected payload: %v", got)
	}
	release()
}

type fakeFrameIO struct {
	payload []byte
}

func (f fakeFrameIO) ReadFrame(net.Conn, time.Duration, transport.FrameContext) ([]byte, error) {
	return append([]byte(nil), f.payload...), nil
}

func (f fakeFrameIO) WriteFrame(net.Conn, []byte, time.Duration, transport.FrameContext) error {
	return nil
}
