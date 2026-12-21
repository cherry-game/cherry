package pomeloMessage

import (
	"strings"

	clog "github.com/cherry-game/cherry/logger"
)

// Codec holds the route dictionary and encoding options for one parser or
// client. The zero value is ready to use: no dictionary, no compression.
// Configure it before concurrent encode/decode calls; it is not safe for
// concurrent configuration changes while Encode/Decode are running.
type Codec struct {
	dataCompression bool
	routes          map[string]uint16
	codes           map[uint16]string
}

// SetDictionary installs the route compression dictionary.
func (c *Codec) SetDictionary(dict map[string]uint16) {
	if dict == nil {
		return
	}

	if c.routes == nil {
		c.routes = make(map[string]uint16, len(dict))
		c.codes = make(map[uint16]string, len(dict))
	}

	for route, code := range dict {
		r := strings.TrimSpace(route) // trim leading and trailing spaces

		// duplication check
		if _, ok := c.routes[r]; ok {
			clog.Errorf("Duplicated route. [route = %s, code = %d]", r, code)
			return
		}

		if _, ok := c.codes[code]; ok {
			clog.Errorf("Duplicated route. [route = %s, code = %d]", r, code)
			return
		}

		// update map, using last value when key duplicated
		c.routes[r] = code
		c.codes[code] = r
	}
}

// Dictionary returns the installed route dictionary map.
func (c *Codec) Dictionary() map[string]uint16 {
	if c == nil {
		return nil
	}
	return c.routes
}

// SetDataCompression enables or disables deflate compression of message payloads.
func (c *Codec) SetDataCompression(compression bool) {
	c.dataCompression = compression
}

// DataCompression reports whether payload compression is enabled.
func (c *Codec) DataCompression() bool {
	return c != nil && c.dataCompression
}

// GetRoute maps a compressed route code back to its route string.
func (c *Codec) GetRoute(code uint16) (route string, found bool) {
	if c == nil {
		return "", false
	}
	route, found = c.codes[code]
	return route, found
}

// GetCode maps a route string to its compressed code.
func (c *Codec) GetCode(route string) (code uint16, found bool) {
	if c == nil {
		return 0, false
	}
	code, found = c.routes[route]
	return code, found
}

// EncodeMessage encodes a message with this codec's route dictionary and
// compression options.
func (c *Codec) EncodeMessage(m *Message) ([]byte, error) {
	return Encode(m, c)
}

// DecodeMessage decodes a message with this codec's route dictionary.
func (c *Codec) DecodeMessage(data []byte) (Message, error) {
	return Decode(data, c)
}
