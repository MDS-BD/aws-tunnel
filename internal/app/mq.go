package app

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"strconv"
	"sync"

	"github.com/rs/zerolog"

	"github.com/MDS-BD/aws-tunnel/internal/cache"
	"github.com/MDS-BD/aws-tunnel/internal/cloud"
	"github.com/MDS-BD/aws-tunnel/internal/picker"
)

const (
	mqKeyPrefix           = "mq:"
	mqPlainBasePort       = 5672
	mqPassthroughBasePort = 5671
)

type MQCmd struct {
	LocalPort      int  `default:"0" env:"AWS_TUNNEL_MQ_LOCAL_PORT" help:"Base local port; the next free one is used when busy (0 = 5672, or 5671 with --tls-passthrough). --local overrides it." name:"local-base"`
	TLSPassthrough bool `env:"AWS_TUNNEL_MQ_TLS_PASSTHROUGH" help:"Forward TLS AMQP unchanged (amqps://) instead of serving plain AMQP locally and terminating TLS in aws-tunnel." name:"tls-passthrough"`
}

func (c *MQCmd) Run(ctx context.Context, s *Session) error {
	endpoint, err := c.pickEndpoint(ctx, s)
	if err != nil {
		return err
	}
	target, err := s.PickTarget(ctx)
	if err != nil {
		return err
	}
	s.SaveCache(ctx)

	if c.TLSPassthrough {
		return c.runPassthrough(ctx, s, target, endpoint)
	}
	return c.runPlain(ctx, s, target, endpoint)
}

func (c *MQCmd) runPassthrough(ctx context.Context, s *Session, target string, endpoint cloud.MQEndpoint) error {
	tunnelAddr, tunnelDone, err := s.OpenTunnel(ctx, target, endpoint.Host, endpoint.Port, c.basePort(mqPassthroughBasePort))
	if err != nil {
		return err
	}
	_, localPort, _ := net.SplitHostPort(tunnelAddr)

	log := zerolog.Ctx(ctx)
	log.Info().Msg("MQ tunnel ready on " + tunnelAddr + " — Ctrl+C to stop")
	log.Info().Msg("connect with: amqps://localhost:" + localPort)
	log.Info().Msg("use the broker's configured username and password; TLS verification uses the broker hostname, so configure your client SNI/server-name override for " + endpoint.Host + " or map that hostname to 127.0.0.1 in /etc/hosts and pin --local " + strconv.Itoa(endpoint.Port))
	return s.WaitTunnel(ctx, tunnelDone, nil)
}

// runPlain serves plain AMQP on loopback and opens a verified TLS session to the broker per connection.
func (c *MQCmd) runPlain(ctx context.Context, s *Session, target string, endpoint cloud.MQEndpoint) error {
	ln, err := c.listenPlain(s)
	if err != nil {
		return err
	}
	defer ln.Close()

	// The SSM forward is internal: clients only ever reach the plain listener.
	tunnelPort, err := freePortFrom(0)
	if err != nil {
		return err
	}
	tunnelAddr, tunnelDone, err := s.openTunnelAt(ctx, target, endpoint.Host, endpoint.Port, tunnelPort)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	bridgeDone := make(chan error, 1)
	go func() {
		bridgeDone <- serveTLSBridge(ctx, ln, tunnelAddr, &tls.Config{ServerName: endpoint.Host, MinVersion: tls.VersionTLS12})
	}()

	log := zerolog.Ctx(ctx)
	log.Info().Msg("MQ proxy ready on " + ln.Addr().String() + " — Ctrl+C to stop")
	log.Info().Msg("connect with: amqp://localhost:" + strconv.Itoa(listenPort(ln)))
	log.Info().Msg("use the broker's configured username and password; aws-tunnel verifies TLS to " + endpoint.Host + " (plain AMQP stays on loopback)")

	select {
	case <-ctx.Done():
		log.Info().Msg("shutting down…")
		return nil
	case err := <-tunnelDone:
		return fmt.Errorf("ssm tunnel closed: %w", err)
	case err := <-bridgeDone:
		return fmt.Errorf("mq proxy: %w", err)
	}
}

// listenPlain binds the client-facing listener: exactly --local when set, else the first free port from the base.
func (c *MQCmd) listenPlain(s *Session) (net.Listener, error) {
	if s.LocalPort == 0 {
		return ListenFrom(c.basePort(mqPlainBasePort))
	}
	ln, err := net.Listen("tcp", net.JoinHostPort("localhost", strconv.Itoa(s.LocalPort)))
	if err != nil {
		return nil, fmt.Errorf("listen on --local %d: %w", s.LocalPort, err)
	}
	return ln, nil
}

func (c *MQCmd) basePort(def int) int {
	if c.LocalPort != 0 {
		return c.LocalPort
	}
	return def
}

// serveTLSBridge accepts plain connections on ln and pipes each through a TLS client session dialed to upstream.
// It returns nil once ctx ends, closing ln and every open connection.
func serveTLSBridge(ctx context.Context, ln net.Listener, upstream string, tlsConfig *tls.Config) error {
	log := zerolog.Ctx(ctx)
	dialer := &tls.Dialer{Config: tlsConfig}
	var wg sync.WaitGroup
	defer wg.Wait()
	stop := context.AfterFunc(ctx, func() { _ = ln.Close() })
	defer stop()

	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		wg.Go(func() {
			defer conn.Close()
			remote, err := dialer.DialContext(ctx, "tcp", upstream)
			if err != nil {
				log.Warn().Err(err).Msg("MQ TLS connection to broker failed")
				return
			}
			defer remote.Close()
			closeBoth := context.AfterFunc(ctx, func() { _ = conn.Close(); _ = remote.Close() })
			defer closeBoth()
			pipe(conn, remote)
		})
	}
}

// pipe copies both directions until either side ends, then closes both so the other copy unblocks.
func pipe(a, b net.Conn) {
	done := make(chan struct{}, 2)
	cp := func(dst, src net.Conn) {
		_, _ = io.Copy(dst, src) // resets and closed-conn errors are routine at teardown
		done <- struct{}{}
	}
	go cp(a, b)
	go cp(b, a)
	<-done
	_ = a.Close()
	_ = b.Close()
	<-done
}

func (c *MQCmd) pickEndpoint(ctx context.Context, s *Session) (cloud.MQEndpoint, error) {
	listing := cache.Listing[cloud.MQEndpoint](s.Store, "mq-endpoints")
	endpoints, fetched, err := cache.Get(ctx, listing, s.CacheTTL, s.Refresh,
		func(ctx context.Context) ([]cloud.MQEndpoint, error) { return cloud.ListMQEndpoints(ctx, s.Cfg) })
	if err != nil {
		return cloud.MQEndpoint{}, err
	}
	zerolog.Ctx(ctx).Debug().Bool("fetched", fetched).Int("count", len(endpoints)).Msg("MQ endpoints loaded")

	endpointKey := func(e cloud.MQEndpoint) string {
		return mqKeyPrefix + e.BrokerID + ":" + e.Host + ":" + strconv.Itoa(e.Port)
	}
	cache.Rank(s.Store, endpoints, endpointKey, func(e cloud.MQEndpoint) string {
		return e.BrokerName + " " + e.BrokerID + " instance " + strconv.Itoa(e.Instance) + " " + e.Host + ":" + strconv.Itoa(e.Port)
	})

	endpoint, err := picker.Pick(endpoints, "RabbitMQ endpoint", header("select a RabbitMQ broker endpoint", listing.FetchedAt), mqEndpointLabel)
	if err != nil {
		return cloud.MQEndpoint{}, err
	}
	s.Store.Touch(endpointKey(endpoint))
	return endpoint, nil
}

func mqEndpointLabel(e cloud.MQEndpoint) string {
	return e.BrokerName + "  " + e.BrokerID + "  instance " + strconv.Itoa(e.Instance) + "  " + net.JoinHostPort(e.Host, strconv.Itoa(e.Port))
}
