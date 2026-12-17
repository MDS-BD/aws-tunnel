package cloud

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
)

func TestParseEndpointURL(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		host     string
		port     int
		wantOkay bool
	}{
		{"default port", "amqps://b-123.mq.eu-west-1.amazonaws.com", "b-123.mq.eu-west-1.amazonaws.com", 5671, true},
		{"explicit port", "amqps://b-123.mq.eu-west-1.amazonaws.com:9876", "b-123.mq.eu-west-1.amazonaws.com", 9876, true},
		{"scheme case-insensitive", "AMQPS://broker.example:5672/", "broker.example", 5672, true},
		{"ipv6", "amqps://[2001:db8::1]:5672", "2001:db8::1", 5672, true},
		{"plain AMQP", "amqp://broker.example", "", 0, false},
		{"HTTP console", "https://broker.example:15671", "", 0, false},
		{"missing hostname", "amqps://:5671", "", 0, false},
		{"empty port", "amqps://broker.example:", "", 0, false},
		{"nonnumeric port", "amqps://broker.example:abc", "", 0, false},
		{"zero port", "amqps://broker.example:0", "", 0, false},
		{"port too large", "amqps://broker.example:65536", "", 0, false},
		{"userinfo", "amqps://user:password@broker.example", "", 0, false},
		{"query", "amqps://broker.example?token=x", "", 0, false},
		{"path", "amqps://broker.example/console", "", 0, false},
		{"malformed", "amqps://[::1", "", 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			host, port, ok := parseEndpointURL(tt.input, "amqps", rabbitMQDefaultPort)
			if host != tt.host || port != tt.port || ok != tt.wantOkay {
				t.Errorf("parseEndpointURL(%q) = (%q, %d, %v), want (%q, %d, %v)", tt.input, host, port, ok, tt.host, tt.port, tt.wantOkay)
			}
		})
	}
	t.Run("console default port", func(t *testing.T) {
		host, port, ok := parseEndpointURL("https://b-1.mq.eu-west-1.on.aws", "https", consoleDefaultPort)
		if host != "b-1.mq.eu-west-1.on.aws" || port != 443 || !ok {
			t.Errorf("parseEndpointURL(console) = (%q, %d, %v)", host, port, ok)
		}
	})
	t.Run("console rejects AMQPS", func(t *testing.T) {
		if _, _, ok := parseEndpointURL("amqps://b-1.mq.eu-west-1.on.aws", "https", consoleDefaultPort); ok {
			t.Error("parseEndpointURL accepted amqps:// as a console URL")
		}
	})
}

func TestListMQEndpoints(t *testing.T) {
	var listRequests, describeRequests int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/brokers":
			listRequests++
			switch r.URL.Query().Get("nextToken") {
			case "":
				fmt.Fprint(w, `{"brokerSummaries":[{"brokerId":"rabbit-1","brokerName":"events","engineType":"RABBITMQ"},{"brokerId":"activemq-1","brokerName":"legacy","engineType":"ACTIVEMQ"}],"nextToken":"page-2"}`)
			case "page-2":
				fmt.Fprint(w, `{"brokerSummaries":[{"brokerId":"rabbit-2","brokerName":"events-ha","engineType":"RABBITMQ"}]}`)
			default:
				t.Errorf("unexpected nextToken %q", r.URL.Query().Get("nextToken"))
				http.Error(w, "unexpected page", http.StatusBadRequest)
			}
		case "/v1/brokers/rabbit-1":
			describeRequests++
			fmt.Fprint(w, `{"brokerId":"rabbit-1","brokerName":"events","engineType":"RABBITMQ","brokerInstances":[{"consoleURL":"https://one.rabbit.example","endpoints":["amqps://one.rabbit.example","amqp://plain.rabbit.example","https://one.rabbit.example:15671"]},{"endpoints":["amqps://two.rabbit.example:5679"]}]}`)
		case "/v1/brokers/rabbit-2":
			describeRequests++
			fmt.Fprint(w, `{"brokerId":"rabbit-2","brokerName":"events-ha","engineType":"RABBITMQ","brokerInstances":[{"consoleURL":"https://three.rabbit.example:8443/","endpoints":["amqps://three.rabbit.example:6671"]}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	cfg := aws.Config{
		Region:       "us-east-1",
		Credentials:  aws.NewCredentialsCache(credentials.NewStaticCredentialsProvider("access", "secret", "")),
		BaseEndpoint: aws.String(server.URL),
		HTTPClient:   server.Client(),
	}
	consoles, err := ListMQConsoles(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	wantConsoles := []MQConsole{
		{BrokerID: "rabbit-1", BrokerName: "events", Host: "one.rabbit.example", Instance: 1, Port: 443},
		{BrokerID: "rabbit-2", BrokerName: "events-ha", Host: "three.rabbit.example", Instance: 1, Port: 8443},
	}
	if !reflect.DeepEqual(consoles, wantConsoles) {
		t.Errorf("ListMQConsoles() = %+v, want %+v", consoles, wantConsoles)
	}
	listRequests, describeRequests = 0, 0

	got, err := ListMQEndpoints(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	want := []MQEndpoint{
		{BrokerID: "rabbit-1", BrokerName: "events", Host: "one.rabbit.example", Instance: 1, Port: 5671},
		{BrokerID: "rabbit-1", BrokerName: "events", Host: "two.rabbit.example", Instance: 2, Port: 5679},
		{BrokerID: "rabbit-2", BrokerName: "events-ha", Host: "three.rabbit.example", Instance: 1, Port: 6671},
	}
	if !reflect.DeepEqual(got, want) {
		actual, _ := json.Marshal(got)
		expected, _ := json.Marshal(want)
		t.Errorf("ListMQEndpoints() = %s, want %s", actual, expected)
	}
	if listRequests != 2 || describeRequests != 2 {
		t.Errorf("got %d list requests and %d describe requests, want 2 of each", listRequests, describeRequests)
	}
}
