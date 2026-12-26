package config

import (
	"fmt"
	"net"
	"strconv"
)

func grpcAddress(name string, allowEmptyHost bool) (string, error) {
	value, err := required(name)
	if err != nil {
		return "", err
	}
	host, port, err := net.SplitHostPort(value)
	if err != nil || (!allowEmptyHost && host == "") {
		return "", fmt.Errorf("ENV %s must be a host:port address", name)
	}
	number, err := strconv.Atoi(port)
	if err != nil || number < 1 || number > 65535 {
		return "", fmt.Errorf("ENV %s must have a port between 1 and 65535", name)
	}
	return value, nil
}
