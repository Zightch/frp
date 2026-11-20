// Package framebuf 按业务 body 档位池化读取业务帧。
//
// transport 只负责帧定界；业务头长度和档位策略在这一层，传输层不认识业务格式。
// 档位只由业务 body 决定，实际缓冲是「档位 + protocol.HeaderLen」：小帧占小缓冲，
// 不按最大帧长统一取整。否则接收队列里每条待消费帧都背着一块 64 KiB 缓冲，
// 而水位只按 body 字节计数，内存会放大几十倍。
package framebuf

import (
	"net"
	"sync"
	"time"

	"github.com/zightch/frp/frps/pkg/protocol"
	"github.com/zightch/frp/frps/pkg/transport"
)

// frameBodyClasses 是业务 body 档位上限。
var frameBodyClasses = [9]int{
	64, 256, 1024, 2 * 1024, 4 * 1024, 8 * 1024, 16 * 1024, 32 * 1024, 64 * 1024,
}

// noClass 表示帧长超出当前业务 body 上限，缓冲按实际长度临时分配。
const noClass = -1

type bufferPool struct {
	pools [len(frameBodyClasses)]sync.Pool
}

func newBufferPool() *bufferPool {
	pool := &bufferPool{}
	for index, body := range frameBodyClasses {
		size := body + protocol.HeaderLen
		pool.pools[index].New = func() any {
			return make([]byte, size)
		}
	}
	return pool
}

var frameBuffers = newBufferPool()

// get 取一块能装下整帧的缓冲，返回缓冲及其档位。
func (p *bufferPool) get(length int) ([]byte, int) {
	for index, body := range frameBodyClasses {
		if length <= body+protocol.HeaderLen {
			return p.pools[index].Get().([]byte), index
		}
	}
	return make([]byte, length), noClass
}

// put 只回收本池发出的整块缓冲，避免把外部切片塞进错误档位。
func (p *bufferPool) put(buffer []byte, class int) {
	if class == noClass {
		return
	}
	if cap(buffer) != frameBodyClasses[class]+protocol.HeaderLen {
		return
	}
	p.pools[class].Put(buffer)
}

// ReadFrameOwned 读入一帧，返回整帧缓冲和归还动作。
// 返回的切片容量是「body 档位 + protocol.HeaderLen」；调用方处理完这一帧后
// 必须调用 release 一次。
func ReadFrameOwned(conn net.Conn, timeout time.Duration) ([]byte, func(), error) {
	length, err := transport.ReadFrameLength(conn, timeout)
	if err != nil {
		return nil, nil, err
	}

	buffer, class := frameBuffers.get(length)
	frame := buffer[:length]
	if err := transport.ReadFrameBody(conn, timeout, frame); err != nil {
		frameBuffers.put(buffer, class)
		return nil, nil, err
	}
	var once sync.Once
	return frame, func() {
		once.Do(func() { frameBuffers.put(buffer, class) })
	}, nil
}

// ReadFrameFrom 在真实传输上走池化读；脚本化或自定义 FrameIO 退回它自己的
// ReadFrame，那条路径本来就按实际长度分配。
func ReadFrameFrom(frames transport.FrameIO, conn net.Conn, timeout time.Duration, context transport.FrameContext) ([]byte, func(), error) {
	if _, ok := frames.(transport.RealFrameIO); ok {
		return ReadFrameOwned(conn, timeout)
	}
	data, err := frames.ReadFrame(conn, timeout, context)
	if err != nil {
		return nil, nil, err
	}
	return data, func() {}, nil
}
