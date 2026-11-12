package client

import "net"

// closeTCPWrite 关闭写方向，保留读方向继续排空对端剩余数据。
func closeTCPWrite(conn net.Conn) error {
	if closeWriter, ok := conn.(interface{ CloseWrite() error }); ok {
		return closeWriter.CloseWrite()
	}
	return conn.Close()
}
