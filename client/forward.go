package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
)

type forward struct {
	listener *net.TCPListener
	cancel   context.CancelFunc
	workers  sync.WaitGroup
}

func listenIP(p object) (net.IP, error) {
	ip := net.IPv4(127, 0, 0, 1)
	if raw, ok := p["listenIp"].(string); ok {
		ip = net.ParseIP(raw)
		if ip == nil || ip.IsUnspecified() || ip.IsMulticast() {
			return nil, errors.New("listenIp must be a specific local IP")
		}
	}
	return ip, nil
}
func openForward(parent context.Context, _ string, p object) (channel, error) {
	ip, err := listenIP(p)
	if err != nil {
		return nil, err
	}
	listener, err := net.ListenTCP("tcp", &net.TCPAddr{IP: ip})
	if err != nil {
		return nil, err
	}
	// The listener lives for the session, beyond the open request.
	ctx, cancel := context.WithCancel(parent)
	f := &forward{listener: listener, cancel: cancel}
	target := net.JoinHostPort(p["host"].(string), fmt.Sprint(p["port"]))
	f.workers.Add(1)
	go f.accept(ctx, target)
	return f, nil
}

func (f *forward) accept(ctx context.Context, target string) {
	defer f.workers.Done()
	for {
		src, err := f.listener.AcceptTCP()
		if err != nil {
			return
		}
		f.workers.Add(1)
		go func() {
			defer f.workers.Done()
			defer src.Close()
			dst, err := new(net.Dialer).DialContext(ctx, "tcp", target)
			if err != nil {
				return
			}
			defer dst.Close()
			stop := context.AfterFunc(ctx, func() { src.Close(); dst.Close() })
			defer stop()
			// Preserve TCP half-close so a peer can still read a final response.
			done := make(chan struct{})
			go func() {
				io.Copy(dst, src)
				dst.(*net.TCPConn).CloseWrite()
				close(done)
			}()
			io.Copy(src, dst)
			src.CloseWrite()
			<-done
		}()
	}
}

func (f *forward) invoke(context.Context, string, string, object) (any, error) {
	return nil, denied
}

func (f *forward) endpoint(id string) object {
	addr := f.listener.Addr().(*net.TCPAddr)
	return object{"sessionId": id, "ip": addr.IP.String(), "port": addr.Port}
}
func (f *forward) close() error {
	err := f.listener.Close()
	f.cancel()
	f.workers.Wait()
	return err
}
