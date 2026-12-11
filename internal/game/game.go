// Package game holds a title's identity and value helpers shared by titles.
// Shared protocol and service packages never import a concrete title.
package game

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"

	"github.com/dead-game-entrepreneurs/angelware/internal/service/stun"
)

// Info is a title's identity and default listeners.
type Info struct {
	Key string
	// Name and Platform are the README's display name and platform, reported
	// by the public stats document; they never go on the wire.
	Name, Platform             string
	TitleIDs                   []uint32
	TCPPort, STUNPort, AltPort int
	Mode                       stun.Mode
	// DiscoveryOnly titles use their own native peer transport. They can share
	// discovery sockets using a separate wire-version router or, when the
	// format overlaps an SDK member, its common real-address discovery policy.
	DiscoveryVersion uint16
	DiscoveryOnly    bool
}

// DecodeSettings reads a title's options object, rejecting unknown fields.
func DecodeSettings(raw json.RawMessage, out any) error {
	if len(raw) == 0 {
		return nil
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(out); err != nil {
		return err
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return fmt.Errorf("expected one game options object")
	}
	return nil
}
