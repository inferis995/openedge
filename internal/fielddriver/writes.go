package fielddriver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/commands"
	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// onWrite takes a command from core-api, which has checked who asks, the
// interlocks and the range, and has converted the value to the device's
// units.
func (r *Runtime) onWrite(_ string, payload []byte) {
	var cmd models.WriteCommand
	// A number stays as it was written: a 64-bit one has more digits than a
	// float64.
	d := json.NewDecoder(bytes.NewReader(payload))
	d.UseNumber()
	if err := d.Decode(&cmd); err != nil {
		log.Printf("a command that cannot be read was refused: %v", err)
		r.refuse(&cmd, "the command cannot be read: "+err.Error())
		return
	}
	select {
	case r.writes <- &cmd:
	default:
		r.refuse(&cmd, "too many commands are waiting for this gateway")
	}
}

// refusal is a command that is not executed.
type refusal struct {
	cmd *models.WriteCommand
	why string
}

// refuse has a command answered by refuseLoop: the answer waits for the
// broker, and the goroutine a command arrives on is the one that hears it.
func (r *Runtime) refuse(cmd *models.WriteCommand, why string) {
	select {
	case r.refused <- refusal{cmd, why}:
	default:
		log.Printf("command for tag %d dropped: %s", cmd.TagID, why)
	}
}

func (r *Runtime) refuseLoop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case x := <-r.refused:
			r.answer(x.cmd, false, x.why, nil)
		}
	}
}

// writeLoop executes the commands one at a time, in the order they came: two
// bits of one word written together lost one of the two.
func (r *Runtime) writeLoop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case cmd := <-r.writes:
			ok, message, back := r.execute(ctx, cmd)
			r.answer(cmd, ok, message, back)
		}
	}
}

//nolint:gocyclo // one reason to refuse after the other
func (r *Runtime) execute(ctx context.Context, cmd *models.WriteCommand) (ok bool, message string, back interface{}) {
	refuse := func(format string, args ...interface{}) (bool, string, interface{}) {
		return false, fmt.Sprintf(format, args...), nil
	}
	// A command is executed only while it is fresh: one that sat in a queue
	// across a dropped link is a decision nobody is taking now.
	if cmd.IssuedAt == 0 {
		return refuse(commands.MissingTimestamp)
	}
	limit := r.maxAge(ctx)
	if fresh, age := commands.Fresh(cmd.IssuedAt, time.Now(), limit); !fresh {
		return refuse("%s", commands.RefusalMessage(age, limit))
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.cfg == nil {
		return refuse("the driver has not read its configuration yet")
	}
	// The address and the type are the tag's, not the command's: it is the
	// tag that was checked.
	tag := r.cfg.Tag(cmd.TagID)
	if tag == nil {
		return refuse("tag %d is not on this gateway", cmd.TagID)
	}
	if (cmd.Code != "" && cmd.Code != tag.Code) || (cmd.DataType != "" && cmd.DataType != tag.DataType) {
		// The platform knows an address this driver has not read yet.
		r.Reload()
		return refuse("the tag's configuration has just changed: write it again")
	}
	writer, can := r.proto.(Writer)
	if r.simulate != nil {
		writer, can = r.simulate, true
	}
	switch {
	case !r.cfg.Gateway.Enabled:
		return refuse("the gateway is switched off")
	case !tag.Enabled:
		return refuse("the tag is switched off")
	case r.fatal != nil:
		return refuse("the gateway is not configured properly: %v", r.fatal)
	case r.cfg.rejected[tag.ID] != nil:
		return refuse("the tag is not configured properly: %v", r.cfg.rejected[tag.ID])
	case tag.WriteAccess == models.WriteAccessNone:
		return refuse("the tag is read-only")
	case !can:
		return refuse("this protocol only reads")
	}
	w := Write{Tag: tag, Release: cmd.Release}
	if !w.Release {
		var err error
		if w.Value, err = models.NormalizeWriteValue(cmd.Value, tag.DataType); err != nil {
			return refuse("%v", err)
		}
	}
	ctx, cancel := context.WithTimeout(ctx, commands.DeviceTime)
	defer cancel()
	var done Written
	err := safely("writing", func() (err error) {
		done, err = writer.Write(ctx, &w)
		return err
	})
	r.gate.wrote(tag.ID)
	if err != nil {
		return refuse("%v", err)
	}
	if done.Later || w.Release {
		return true, first(done.Message, "written"), nil
	}
	if done.Read == nil && done.ReadErr == nil {
		return true, first(done.Message, "written; this device does not let it be read back"), nil
	}
	ok, message, back = commands.ReadBackResult(w.Value, done.Read, done.ReadErr, tag.DataType)
	if done.Read != nil {
		// What the device holds, whether or not it is what was asked: the
		// screen shows it now, not at the next reading.
		v := Reading{Tag: tag.ID, Value: done.Read, readBack: true}
		if r.simulate != nil {
			v.Quality, v.Reason = models.QualityUncertain, models.ReasonSimulated
		}
		r.Report(v)
	}
	if ok {
		message = first(done.Message, message)
	}
	return ok, message, back
}

func first(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func (r *Runtime) answer(cmd *models.WriteCommand, ok bool, message string, back interface{}) {
	r.stateMu.Lock()
	if ok {
		r.writesOK++
	} else {
		r.writesBad++
		r.lastWrite = message
	}
	r.stateMu.Unlock()
	log.Printf("command for tag %d (%v): %s", cmd.TagID, cmd.Value, message)
	b, err := json.Marshal(models.WriteResult{ID: cmd.ID, TagID: cmd.TagID, Success: ok, Message: message, ReadBack: back,
		Timestamp: time.Now().UnixMilli(), RecipeRunID: cmd.RecipeRunID})
	if err == nil {
		err = r.conn.PublishQuiet(fmt.Sprintf("cmd/write/result/%d", r.GatewayID), b, 1, false)
	}
	if err != nil {
		log.Printf("the outcome of the command for tag %d was not sent: %v", cmd.TagID, err)
	}
}

// commandAge is how old a command may be, as the platform's settings say.
func (r *Runtime) commandAge(ctx context.Context) time.Duration {
	return commands.MaxAgeFromDB(ctx, r.DB)
}

// ErrReadOnly is a point its protocol has no way to write.
var ErrReadOnly = errors.New("this point can only be read")
