package kafka

import (
	"context"

	kafkago "github.com/segmentio/kafka-go"

	"github.com/deadOk-core/GoTemplate/internal/config"
)

type Writer struct {
	writer    *kafkago.Writer
	transport *kafkago.Transport
}

func NewWriter(cfg config.BrokerConfig) *Writer {
	return NewTopicWriter(cfg, cfg.EventsTopic)
}

func NewTopicWriter(cfg config.BrokerConfig, topic string) *Writer {
	transport := &kafkago.Transport{DialTimeout: cfg.RequestTimeout}
	return &Writer{transport: transport, writer: &kafkago.Writer{
		Addr: kafkago.TCP(cfg.Brokers...), Topic: topic, Balancer: &kafkago.Hash{},
		RequiredAcks: kafkago.RequireAll, Async: false, MaxAttempts: 1, BatchSize: 1,
		ReadTimeout: cfg.RequestTimeout, WriteTimeout: cfg.RequestTimeout, Transport: transport,
		AllowAutoTopicCreation: false,
	}}
}

func (w *Writer) WriteMessages(ctx context.Context, messages ...kafkago.Message) error {
	return w.writer.WriteMessages(ctx, messages...)
}

func (w *Writer) Close() error {
	err := w.writer.Close()
	w.transport.CloseIdleConnections()
	return err
}
