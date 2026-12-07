package testutil

import (
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"strconv"
	"sync"
	"time"
)

// Socks5Server 是仅用于测试的 SOCKS5 CONNECT 代理，支持可选用户名密码。
type Socks5Server struct {
	listener net.Listener
	username string
	password string

	mu       sync.Mutex
	connects []string
	conns    map[net.Conn]struct{}
	closed   bool
}

func StartSocks5(username, password string) (*Socks5Server, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	server := &Socks5Server{
		listener: listener,
		username: username,
		password: password,
		conns:    make(map[net.Conn]struct{}),
	}
	go server.acceptLoop()
	return server, nil
}

func (s *Socks5Server) Addr() string { return s.listener.Addr().String() }

func (s *Socks5Server) Port() int { return s.listener.Addr().(*net.TCPAddr).Port }

func (s *Socks5Server) ConnectTargets() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.connects...)
}

func (s *Socks5Server) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	conns := make([]net.Conn, 0, len(s.conns))
	for conn := range s.conns {
		conns = append(conns, conn)
	}
	s.mu.Unlock()
	_ = s.listener.Close()
	for _, conn := range conns {
		_ = conn.Close()
	}
}

func (s *Socks5Server) acceptLoop() {
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			return
		}
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			_ = conn.Close()
			return
		}
		s.conns[conn] = struct{}{}
		s.mu.Unlock()
		go s.handle(conn)
	}
}

func (s *Socks5Server) handle(conn net.Conn) {
	defer func() {
		s.mu.Lock()
		delete(s.conns, conn)
		s.mu.Unlock()
		_ = conn.Close()
	}()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))

	header := make([]byte, 2)
	if _, err := io.ReadFull(conn, header); err != nil || header[0] != 0x05 {
		return
	}
	methods := make([]byte, int(header[1]))
	if _, err := io.ReadFull(conn, methods); err != nil {
		return
	}
	requireAuth := s.username != ""
	selected := byte(0x00)
	if requireAuth {
		selected = 0x02
	}
	methodOK := false
	for _, method := range methods {
		if method == selected {
			methodOK = true
		}
	}
	if !methodOK {
		_, _ = conn.Write([]byte{0x05, 0xFF})
		return
	}
	if _, err := conn.Write([]byte{0x05, selected}); err != nil {
		return
	}
	if requireAuth {
		if !s.readAuth(conn) {
			return
		}
	}

	request := make([]byte, 4)
	if _, err := io.ReadFull(conn, request); err != nil || request[0] != 0x05 || request[1] != 0x01 {
		return
	}
	host, err := readAddr(conn, request[3])
	if err != nil {
		return
	}
	portBytes := make([]byte, 2)
	if _, err = io.ReadFull(conn, portBytes); err != nil {
		return
	}
	port := binary.BigEndian.Uint16(portBytes)
	target := net.JoinHostPort(host, strconv.Itoa(int(port)))

	s.mu.Lock()
	s.connects = append(s.connects, target)
	s.mu.Unlock()

	remote, err := net.DialTimeout("tcp", target, 5*time.Second)
	if err != nil {
		_, _ = conn.Write([]byte{0x05, 0x05, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
		return
	}
	defer remote.Close()
	_, _ = conn.Write([]byte{0x05, 0x00, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
	_ = conn.SetDeadline(time.Time{})

	done := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(remote, conn); done <- struct{}{} }()
	go func() { _, _ = io.Copy(conn, remote); done <- struct{}{} }()
	<-done
}

func (s *Socks5Server) readAuth(conn net.Conn) bool {
	header := make([]byte, 2)
	if _, err := io.ReadFull(conn, header); err != nil || header[0] != 0x01 {
		return false
	}
	username := make([]byte, int(header[1]))
	if _, err := io.ReadFull(conn, username); err != nil {
		return false
	}
	length := make([]byte, 1)
	if _, err := io.ReadFull(conn, length); err != nil {
		return false
	}
	password := make([]byte, int(length[0]))
	if _, err := io.ReadFull(conn, password); err != nil {
		return false
	}
	if string(username) != s.username || string(password) != s.password {
		_, _ = conn.Write([]byte{0x01, 0x01})
		return false
	}
	_, _ = conn.Write([]byte{0x01, 0x00})
	return true
}

func readAddr(conn net.Conn, atyp byte) (string, error) {
	switch atyp {
	case 0x01:
		raw := make([]byte, 4)
		if _, err := io.ReadFull(conn, raw); err != nil {
			return "", err
		}
		return net.IP(raw).String(), nil
	case 0x03:
		length := make([]byte, 1)
		if _, err := io.ReadFull(conn, length); err != nil {
			return "", err
		}
		raw := make([]byte, int(length[0]))
		if _, err := io.ReadFull(conn, raw); err != nil {
			return "", err
		}
		return string(raw), nil
	case 0x04:
		raw := make([]byte, 16)
		if _, err := io.ReadFull(conn, raw); err != nil {
			return "", err
		}
		return net.IP(raw).String(), nil
	default:
		return "", fmt.Errorf("unsupported atyp %d", atyp)
	}
}

// BlackholeServer 接受 TCP 连接后立即关闭，用于构造“TCP 可连但代理失败”的受控用例。
type BlackholeServer struct {
	listener net.Listener
	mu       sync.Mutex
	accepts  int
}

func StartBlackhole() (*BlackholeServer, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	server := &BlackholeServer{listener: listener}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			server.mu.Lock()
			server.accepts++
			server.mu.Unlock()
			_ = conn.Close()
		}
	}()
	return server, nil
}

func (s *BlackholeServer) Addr() string { return s.listener.Addr().String() }

func (s *BlackholeServer) Port() int { return s.listener.Addr().(*net.TCPAddr).Port }

func (s *BlackholeServer) Accepts() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.accepts
}

func (s *BlackholeServer) Close() { _ = s.listener.Close() }

// SilentServer 接受连接但不返回任何数据，用于验证超时分类。
type SilentServer struct {
	listener net.Listener
	mu       sync.Mutex
	conns    []net.Conn
}

func StartSilent() (*SilentServer, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	server := &SilentServer{listener: listener}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			server.mu.Lock()
			server.conns = append(server.conns, conn)
			server.mu.Unlock()
		}
	}()
	return server, nil
}

func (s *SilentServer) Port() int { return s.listener.Addr().(*net.TCPAddr).Port }

func (s *SilentServer) Close() {
	_ = s.listener.Close()
	s.mu.Lock()
	for _, conn := range s.conns {
		_ = conn.Close()
	}
	s.mu.Unlock()
}

func ParseHostPort(address string) (string, int) {
	host, portText, _ := net.SplitHostPort(address)
	port, _ := strconv.Atoi(portText)
	return host, port
}
