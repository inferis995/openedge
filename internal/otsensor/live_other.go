//go:build !linux

package otsensor

import (
	"context"
	"errors"
)

func capture(context.Context, string, func(packetSource) error, *Aggregator) error {
	return errors.New("live capture needs Linux (AF_PACKET): read pcap files instead")
}
