package app

import (
	"context"
	"net"
	"strconv"

	"github.com/rs/zerolog"

	"github.com/MDS-BD/aws-tunnel/internal/cache"
	"github.com/MDS-BD/aws-tunnel/internal/cloud"
	"github.com/MDS-BD/aws-tunnel/internal/picker"
)

const mqKeyPrefix = "mq:"

type MQCmd struct {
	LocalPort int `default:"5671" env:"AWS_TUNNEL_MQ_LOCAL_PORT" help:"Base local port; the next free one is used when busy. --local overrides it." name:"local-base"`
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

	tunnelAddr, tunnelDone, err := s.OpenTunnel(ctx, target, endpoint.Host, endpoint.Port, c.LocalPort)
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
