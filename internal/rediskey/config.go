package rediskey

import (
	"errors"
	"math"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/redis/go-redis/v9/maintnotifications"

	"github.com/ralph/industrial-edge-middleware/internal/connconfig"
)

// AnswerIn is how long the server can take to answer.
const AnswerIn = 5 * time.Second

// ParseConfig reads the connection_config of a Redis gateway, or says what is
// wrong with it.
func ParseConfig(connection map[string]interface{}) (*redis.Options, error) {
	r := connconfig.Reader{Map: connection}
	o := &redis.Options{
		Addr: r.Address(6379), DB: r.Number("db", 0, 0, math.MaxInt32), TLSConfig: r.TLS(),
		DialTimeout: AnswerIn, ReadTimeout: AnswerIn, WriteTimeout: AnswerIn, ContextTimeoutEnabled: true,
		// One connection reads and one writes. One that the server closed
		// because nobody used it is made again at once; a server that does
		// not answer is the runtime's to try again.
		PoolSize: 2, PipelinePoolSize: -1, MaxRetries: 1, DialerRetries: 1,
		MaintNotificationsConfig: &maintnotifications.Config{Mode: maintnotifications.ModeDisabled},
	}
	o.Username, o.Password = r.Credentials()
	switch {
	case r.Err != nil:
		return nil, r.Err
	case o.Addr == "":
		return nil, errors.New("the address of the Redis server is missing (host)")
	case o.Username != "" && o.Password == "":
		return nil, errors.New("there is a username and no password")
	}
	return o, nil
}
