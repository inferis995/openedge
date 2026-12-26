package decoder

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// A script has a time limit, but nothing in the JavaScript engine limits its
// memory: one line of it can ask for more than the machine has, and a Go
// process that cannot have memory ends. In a driver that is the gateway's own
// trouble. In core-api it would be everybody's, so there the script runs in a
// process of its own, which has little memory and none of core-api's secrets.

const (
	apartKey = "OPENEDGE_DECODER_APART"
	// apartMemory is what the process can take for the script, besides what it
	// has when it starts: a decoder needs a few MB.
	apartMemory = 512 << 20
	// apartTime is for the process to start too; the script has its own limit.
	apartTime = 15 * time.Second
	maxAnswer = 32 << 20
)

// atOnce bounds what the trials cost the machine.
var atOnce = make(chan struct{}, 2)

// job is what is asked of the process apart, and its answer.
type job struct {
	Script  string    `json:"script"`
	Payload []byte    `json:"payload,omitempty"`
	Topic   string    `json:"topic,omitempty"`
	Now     time.Time `json:"now"`
	Check   bool      `json:"check,omitempty"` // only load the script
}

type answer struct {
	Samples []Sample `json:"samples"`
	Logs    []string `json:"logs"`
	Error   string   `json:"error"`
}

// The program that runs a script apart is the one that asks for it: the
// container has no other.
func init() {
	if os.Getenv(apartKey) == "" {
		return
	}
	most := ownMemory() + apartMemory
	limit := syscall.Rlimit{Cur: most, Max: most}
	if err := syscall.Setrlimit(syscall.RLIMIT_DATA, &limit); err != nil {
		fmt.Fprintln(os.Stderr, "limiting the memory:", err)
		os.Exit(1)
	}
	var j job
	if err := json.NewDecoder(os.Stdin).Decode(&j); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := json.NewEncoder(os.Stdout).Encode(j.run()); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

// ownMemory is the memory the process has already, as the limit counts it: a
// few MB, or hundreds in a program built to look for data races.
func ownMemory() uint64 {
	status, _ := os.ReadFile("/proc/self/status")
	_, data, _ := strings.Cut(string(status), "VmData:")
	data, _, _ = strings.Cut(data, "kB")
	kb, _ := strconv.ParseUint(strings.TrimSpace(data), 10, 40)
	return kb << 10
}

func (j *job) run() (a answer) {
	d, err := Compile(j.Script)
	if err == nil {
		err = d.Check()
	}
	if err == nil && !j.Check {
		var res Result
		res, err = d.Decode(j.Payload, j.Topic, j.Now)
		a.Samples, a.Logs = res.Samples, res.Logs
		for _, s := range a.Samples {
			plain(s.Values)
		}
	}
	if err != nil {
		a.Error = err.Error()
	}
	return a
}

// plain makes text of the numbers JSON does not have: that a field is NaN is
// what somebody who tries a script needs to see.
func plain(v interface{}) interface{} {
	switch x := v.(type) {
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return strconv.FormatFloat(x, 'g', -1, 64)
		}
	case map[string]interface{}:
		for k, y := range x {
			x[k] = plain(y)
		}
	case []interface{}:
		for i, y := range x {
			x[i] = plain(y)
		}
	}
	return v
}

// CheckApart loads a script in a process apart, and says what is wrong with it.
func CheckApart(ctx context.Context, script string) error {
	_, err := apart(ctx, &job{Script: script, Check: true})
	return err
}

// DecodeApart runs a script on a message in a process apart.
func DecodeApart(ctx context.Context, script string, payload []byte, topic string, now time.Time) (Result, error) {
	return apart(ctx, &job{Script: script, Payload: payload, Topic: topic, Now: now})
}

func apart(ctx context.Context, j *job) (Result, error) {
	ctx, cancel := context.WithTimeout(ctx, apartTime)
	defer cancel()
	select {
	case atOnce <- struct{}{}:
		defer func() { <-atOnce }()
	case <-ctx.Done():
		return Result{}, errors.New("other scripts are being tried: try again in a moment")
	}
	self, err := os.Executable()
	if err != nil {
		return Result{}, err
	}
	in, err := json.Marshal(j)
	if err != nil {
		return Result{}, err
	}
	cmd := exec.CommandContext(ctx, self)               //nolint:gosec // this same program
	cmd.Env = []string{apartKey + "=1", "GOMAXPROCS=2"} // each thread has a stack of its own
	var out, problems bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = bytes.NewReader(in), &limited{&out, maxAnswer}, &limited{&problems, 4096}
	var a answer
	if err = cmd.Run(); err == nil {
		dec := json.NewDecoder(&out)
		dec.UseNumber()
		err = dec.Decode(&a)
	}
	switch first, _, _ := strings.Cut(problems.String(), "\n"); {
	case err == nil && a.Error != "":
		return Result{Samples: a.Samples, Logs: a.Logs}, errors.New(a.Error)
	case err == nil:
		return Result{Samples: a.Samples, Logs: a.Logs}, nil
	case ctx.Err() != nil:
		return Result{}, errors.New("decoder stopped: time limit exceeded")
	case strings.Contains(first, "memory") || strings.Contains(first, "makeslice") || strings.Contains(first, "allocate") ||
		strings.Contains(first, "pthread_create"): // no room for the stack of a thread
		return Result{}, fmt.Errorf("decoder stopped: the script asks for more than the %d MB of memory it can have", apartMemory>>20)
	default:
		return Result{}, fmt.Errorf("decoder stopped: %w: %s", err, first)
	}
}

// limited drops what is more than a script can say.
type limited struct {
	w    *bytes.Buffer
	left int
}

func (l *limited) Write(b []byte) (int, error) {
	n := min(len(b), l.left)
	l.left -= n
	if _, err := l.w.Write(b[:n]); err != nil {
		return 0, err
	}
	return len(b), nil
}
