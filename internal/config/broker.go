package config

import (
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"
)

type BrokerConfig struct {
	Brokers          []string
	EventsTopic      string
	CommandsTopic    string
	CommandsDLQTopic string
	ConsumerGroup    string
	ConsumerWorkers  int
	RequestTimeout   time.Duration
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
	commandsTopic, err := required("TRIP_COMMANDS_TOPIC")
	if err != nil {
		return BrokerConfig{}, err
	}
	dlqTopic, err := required("TRIP_COMMANDS_DLQ_TOPIC")
	if err != nil {
		return BrokerConfig{}, err
	}
	group, err := required("CONSUMER_GROUP")
	if err != nil {
		return BrokerConfig{}, err
	}
	workers, err := positiveIntOrDefault("CONSUMER_WORKERS", 3)
	if err != nil {
		return BrokerConfig{}, err
	}
	return BrokerConfig{Brokers: brokers, EventsTopic: topic, CommandsTopic: commandsTopic, CommandsDLQTopic: dlqTopic, ConsumerGroup: group, ConsumerWorkers: workers, RequestTimeout: timeout}, nil
}
