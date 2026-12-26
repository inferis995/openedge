// Package rediskey is the address of a tag of a Redis gateway: a key that
// holds a string, or a field of a hash.
package rediskey

import (
	"errors"
	"strings"
)

// Address is where a value is.
type Address struct {
	Key string
	// Field is the field of the hash at Key, "" for a key that holds a string.
	Field string
}

// Parse reads an address:
//
//	plant:oven1:temp   the string at that key
//	plant:oven1#temp   the field temp of the hash plant:oven1
//
// A # that is part of a name is written \#, and a \ before it \\.
func Parse(text string) (Address, error) {
	var a Address
	var name strings.Builder
	hash := false
	for i := 0; i < len(text); i++ {
		switch c := text[i]; {
		case c == '\\' && i < len(text)-1 && (text[i+1] == '#' || text[i+1] == '\\'):
			i++
			name.WriteByte(text[i])
		case c == '#' && hash:
			return a, errors.New(`the address has two #: write \# for one that is part of a name`)
		case c == '#':
			a.Key, hash = name.String(), true
			name.Reset()
		default:
			name.WriteByte(c)
		}
	}
	if hash {
		a.Field = name.String()
	} else {
		a.Key = name.String()
	}
	if a.Key == "" || (hash && a.Field == "") {
		return a, errors.New("write the key, plant:oven1:temp, or the key of a hash and its field, plant:oven1#temp")
	}
	return a, nil
}
