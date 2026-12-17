package app

import (
	"context"
	"net"
	"strconv"

	"github.com/rs/zerolog"

	"github.com/MDS-BD/aws-tunnel/internal/cache"
	"github.com/MDS-BD/aws-tunnel/internal/cloud"
	"github.com/MDS-BD/aws-tunnel/internal/picker"
	"github.com/MDS-BD/aws-tunnel/internal/proxy"
)

const mqConsoleKeyPrefix = "mq-console:"

type MQConsoleCmd struct {
	Open      bool `default:"true" env:"AWS_TUNNEL_MQ_CONSOLE_OPEN" help:"Open the RabbitMQ management console in the browser once the proxy is ready." negatable:""`
	ProxyPort int  `default:"8080" env:"AWS_TUNNEL_PROXY_PORT" help:"Base port of the local console proxy; the next free one is used when busy."`
}

func (c *MQConsoleCmd) Run(ctx context.Context, s *Session) error {
	console, err := c.pickConsole(ctx, s)
	if err != nil {
		return err
	}
	target, err := s.PickTarget(ctx)
	if err != nil {
		return err
	}
	s.SaveCache(ctx)

	openPath := ""
	if c.Open {
		openPath = "/"
	}
	ln, err := ListenFrom(c.ProxyPort)
	if err != nil {
		return err
	}
	zerolog.Ctx(ctx).Info().Msg("log in with the broker's configured username and password")
	return s.ServeProxy(ctx, target, console.Port, ln, proxy.Options{Host: console.Host}, openPath)
}

func (c *MQConsoleCmd) pickConsole(ctx context.Context, s *Session) (cloud.MQConsole, error) {
	listing := cache.Listing[cloud.MQConsole](s.Store, "mq-consoles")
	consoles, fetched, err := cache.Get(ctx, listing, s.CacheTTL, s.Refresh,
		func(ctx context.Context) ([]cloud.MQConsole, error) { return cloud.ListMQConsoles(ctx, s.Cfg) })
	if err != nil {
		return cloud.MQConsole{}, err
	}
	zerolog.Ctx(ctx).Debug().Bool("fetched", fetched).Int("count", len(consoles)).Msg("MQ consoles loaded")

	consoleKey := func(e cloud.MQConsole) string {
		return mqConsoleKeyPrefix + e.BrokerID + ":" + e.Host + ":" + strconv.Itoa(e.Port)
	}
	cache.Rank(s.Store, consoles, consoleKey, func(e cloud.MQConsole) string {
		return e.BrokerName + " " + e.BrokerID + " instance " + strconv.Itoa(e.Instance) + " " + e.Host
	})

	console, err := picker.Pick(consoles, "RabbitMQ console", header("select a RabbitMQ broker console", listing.FetchedAt),
		func(e cloud.MQConsole) string {
			return e.BrokerName + "  " + e.BrokerID + "  instance " + strconv.Itoa(e.Instance) + "  https://" + net.JoinHostPort(e.Host, strconv.Itoa(e.Port))
		})
	if err != nil {
		return cloud.MQConsole{}, err
	}
	s.Store.Touch(consoleKey(console))
	return console, nil
}
