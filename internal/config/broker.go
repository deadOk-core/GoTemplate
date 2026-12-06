package config

import (
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"
)

type BrokerConfig struct {
	Brokers        []string
	EventsTopic    string
	RequestTimeout time.Duration
}

func loadBrokerConfig() (BrokerConfig, error) {
	raw, err := required("BROKER_BROKERS")
	if err != nil {
		return BrokerConfig{}, err
	}
	brokers := strings.Split(raw, ",")
	for i, value := range brokers {
		address := strings.TrimSpace(value)
		host, port, err := net.SplitHostPort(address)
		if err != nil || host == "" {
			return BrokerConfig{}, fmt.Errorf("ENV BROKER_BROKERS must contain host:port addresses")
		}
		number, err := strconv.Atoi(port)
		if err != nil || number < 1 || number > 65535 {
			return BrokerConfig{}, fmt.Errorf("ENV BROKER_BROKERS must contain valid ports")
		}
		brokers[i] = address
	}
	topic, err := required("TRIP_EVENTS_TOPIC")
	if err != nil {
		return BrokerConfig{}, err
	}
	timeout, err := durationOrDefault("BROKER_REQUEST_TIMEOUT", 5*time.Second)
	if err != nil {
		return BrokerConfig{}, err
	}
	return BrokerConfig{Brokers: brokers, EventsTopic: topic, RequestTimeout: timeout}, nil
}
