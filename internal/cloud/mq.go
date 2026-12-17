package cloud

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/mq"
	"github.com/aws/aws-sdk-go-v2/service/mq/types"
)

const (
	rabbitMQDefaultPort = 5671
	consoleDefaultPort  = 443
)

// MQEndpoint is a TLS AMQP endpoint on one RabbitMQ broker instance.
type MQEndpoint struct {
	BrokerID   string `json:"brokerId"`
	BrokerName string `json:"brokerName"`
	Host       string `json:"host"`
	Instance   int    `json:"instance"`
	Port       int    `json:"port"`
}

// MQConsole is the HTTPS management console of one RabbitMQ broker instance.
type MQConsole struct {
	BrokerID   string `json:"brokerId"`
	BrokerName string `json:"brokerName"`
	Host       string `json:"host"`
	Instance   int    `json:"instance"`
	Port       int    `json:"port"`
}

// ListMQEndpoints returns usable TLS AMQP endpoints for RabbitMQ brokers only.
func ListMQEndpoints(ctx context.Context, cfg aws.Config) ([]MQEndpoint, error) {
	var endpoints []MQEndpoint
	err := eachRabbitMQInstance(ctx, cfg, func(id, name string, i int, instance types.BrokerInstance) {
		for _, raw := range instance.Endpoints {
			if host, port, ok := parseEndpointURL(raw, "amqps", rabbitMQDefaultPort); ok {
				endpoints = append(endpoints, MQEndpoint{BrokerID: id, BrokerName: name, Host: host, Instance: i, Port: port})
			}
		}
	})
	return endpoints, err
}

// ListMQConsoles returns the HTTPS management consoles of RabbitMQ brokers only.
func ListMQConsoles(ctx context.Context, cfg aws.Config) ([]MQConsole, error) {
	var consoles []MQConsole
	err := eachRabbitMQInstance(ctx, cfg, func(id, name string, i int, instance types.BrokerInstance) {
		if host, port, ok := parseEndpointURL(aws.ToString(instance.ConsoleURL), "https", consoleDefaultPort); ok {
			consoles = append(consoles, MQConsole{BrokerID: id, BrokerName: name, Host: host, Instance: i, Port: port})
		}
	})
	return consoles, err
}

// eachRabbitMQInstance calls fn for every instance of every RabbitMQ broker, numbering instances from 1.
func eachRabbitMQInstance(ctx context.Context, cfg aws.Config, fn func(id, name string, i int, instance types.BrokerInstance)) error {
	client := mq.NewFromConfig(cfg)
	brokers := mq.NewListBrokersPaginator(client, &mq.ListBrokersInput{})

	for brokers.HasMorePages() {
		page, err := brokers.NextPage(ctx)
		if err != nil {
			return fmt.Errorf("mq list-brokers: %w", err)
		}
		for _, summary := range page.BrokerSummaries {
			if !isRabbitMQ(summary.EngineType) || aws.ToString(summary.BrokerId) == "" {
				continue
			}
			brokerID := aws.ToString(summary.BrokerId)
			broker, err := client.DescribeBroker(ctx, &mq.DescribeBrokerInput{BrokerId: aws.String(brokerID)})
			if err != nil {
				return fmt.Errorf("mq describe-broker %q: %w", brokerID, err)
			}
			if !isRabbitMQ(broker.EngineType) {
				continue
			}

			name := aws.ToString(broker.BrokerName)
			if name == "" {
				name = aws.ToString(summary.BrokerName)
			}
			id := aws.ToString(broker.BrokerId)
			if id == "" {
				id = brokerID
			}
			for i, instance := range broker.BrokerInstances {
				fn(id, name, i+1, instance)
			}
		}
	}
	return nil
}

// isRabbitMQ matches the engine type case-insensitively: the API returns
// "RabbitMQ" while the SDK enum constant is "RABBITMQ".
func isRabbitMQ(t types.EngineType) bool {
	return strings.EqualFold(string(t), string(types.EngineTypeRabbitmq))
}

// parseEndpointURL accepts only scheme://host[:port][/] and fills in defaultPort when the port is absent.
func parseEndpointURL(raw, scheme string, defaultPort int) (host string, port int, ok bool) {
	u, err := url.Parse(raw)
	if err != nil || !strings.EqualFold(u.Scheme, scheme) || u.Opaque != "" || u.User != nil ||
		u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return "", 0, false
	}
	host = u.Hostname()
	if host == "" || strings.TrimSpace(host) != host || strings.ContainsAny(host, " \t\r\n") {
		return "", 0, false
	}
	port = defaultPort
	if p := u.Port(); p != "" {
		port, err = strconv.Atoi(p)
		if err != nil || port < 1 || port > 65535 {
			return "", 0, false
		}
	} else if strings.HasSuffix(u.Host, ":") {
		return "", 0, false
	}
	return host, port, true
}
