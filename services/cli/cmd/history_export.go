package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/ralph/industrial-edge-middleware/services/cli/internal/api"
)

// exportTimeout covers the largest file the API makes: it is written on the
// server before the first byte arrives.
const exportTimeout = 30 * time.Minute

type exportFlags struct {
	period
	interval, functions, line                      string
	format, layout, separator, decimal, times, lng string
	numbers                                        bool
	output                                         string
	force                                          bool
}

func newHistoryExportCmd() *cobra.Command {
	var o exportFlags
	c := &cobra.Command{
		Use:   "export <tag>...",
		Short: "The history of some tags in a CSV or Excel file",
		Long: `A CSV file or an Excel workbook of up to 200 tags: every reading of the period
as it was stored, or --functions calculated over an --interval. The workbook
also has the statistics, the interruptions and a chart.

--lang it writes the CSV as Excel reads it in Italy (semicolons, decimal
comma, local times); --separator, --decimal and --times change it. A file of
more than 5,000,000 rows (CSV) or 1,000,000 (Excel) is refused, with the number
it would have: ask for a shorter period or an interval.

The file gets the name the server gives it, or the one of -o, whose extension
also says the format; -o - writes a CSV on the standard output.

` + timesHelp + "\n" + tagsHelp,
		Example: `  openedge history export temperatura --start now-7d
  openedge history export 1 2 5 --start 2026-12-01 --end 2027-01-01 --interval 1h -o december.xlsx
  openedge history export 4 --start now-1mo --interval 1d --functions increase --lang it -o energia.csv
  openedge history export 1 --start now-1h -o - | head`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error { return runHistoryExport(cmd, args, &o) },
	}
	o.flags(c.Flags(), "24 hours before the end")
	f := c.Flags()
	f.StringVar(&o.interval, "interval", "", "Calculate over intervals of this length (default: every reading)")
	f.StringVar(&o.functions, "functions", "", "What to calculate, separated by commas (default: average,min,max)")
	f.StringVar(&o.line, "line", "", "linear or step between two readings, in place of the tag's own")
	f.StringVar(&o.format, "format", "", "csv or xlsx (default: from the name of the file, or csv)")
	f.StringVar(&o.layout, "layout", "", "wide (a column per tag; default with --interval) or long (a row per tag and time; default without)")
	f.StringVar(&o.lng, "lang", "", "it or en: headings, and in a CSV its separators")
	f.StringVar(&o.separator, "separator", "", "comma, semicolon or tab")
	f.StringVar(&o.decimal, "decimal", "", "point or comma")
	f.StringVar(&o.times, "times", "", "iso (with the offset) or local")
	f.BoolVar(&o.numbers, "numbers", false, "States as numbers instead of their names")
	f.StringVarP(&o.output, "output", "o", "", "File to write (- for the standard output)")
	f.BoolVar(&o.force, "force", false, "Overwrite the file if it exists")
	return c
}

// settle works out the format, and refuses early what would fail after the
// server's work.
func (o *exportFlags) settle(terminal bool) error {
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(o.output), "."))
	if o.output == "-" {
		ext = ""
	}
	o.format = strings.ToLower(o.format)
	known := ext == "csv" || ext == "xlsx"
	switch {
	case o.format == "" && known:
		o.format = ext
	case o.format == "":
		o.format = "csv"
	case known && ext != o.format:
		return badUsage("--format %s and a file named .%s", o.format, ext)
	}
	if o.output == "-" && o.format == "xlsx" && terminal {
		return badUsage("an Excel workbook cannot be shown on a terminal: write it to a file with -o")
	}
	if flagJSON {
		return badUsage("export makes a file; for JSON use: openedge history query --json")
	}
	return o.free(o.output)
}

// free refuses a name that is taken, or in a directory that is not there.
func (o *exportFlags) free(path string) error {
	if path == "" || path == "-" {
		return nil
	}
	if dir, err := os.Stat(filepath.Dir(path)); err != nil || !dir.IsDir() {
		return badUsage("there is no directory %s", filepath.Dir(path))
	}
	if _, err := os.Stat(path); err == nil && !o.force {
		return badUsage("%s exists: choose another name with -o, or --force to overwrite it", path)
	}
	return nil
}

func (o *exportFlags) values(ids []int) url.Values {
	q := url.Values{"tag_ids": {joinIDs(ids)}, "format": {o.format}}
	o.into(q)
	setAll(q, "interval", o.interval, "functions", strings.ReplaceAll(o.functions, " ", ""), "line", o.line,
		"layout", o.layout, "lang", o.lng, "separator", o.separator, "decimal", o.decimal, "times", o.times)
	if o.numbers {
		q.Set("labels", "false")
	}
	return q
}

func runHistoryExport(cmd *cobra.Command, args []string, o *exportFlags) error {
	if err := o.settle(term.IsTerminal(int(os.Stdout.Fd()))); err != nil {
		return err
	}
	// Ctrl-C removes the half-written file.
	ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ids, err := resolveTags(ctx, historyClient(), args)
	if err != nil {
		return err
	}
	resp, err := GetClient().WithTimeout(exportTimeout).Send(ctx, http.MethodGet, "/api/history/export?"+o.values(ids).Encode(), nil)
	if err != nil {
		return exportFailed(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if o.output == "-" {
		_, err = io.Copy(cmd.OutOrStdout(), resp.Body)
		return err
	}
	path := o.output
	if path == "" {
		path = serverName(resp.Header.Get("Content-Disposition"), o.format)
		if err = o.free(path); err != nil {
			return err
		}
	}
	size, err := saveStream(path, resp.Body)
	if err != nil {
		return err
	}
	rows := resp.Header.Get("X-Rows")
	if rows == "" {
		rows = "?"
	}
	_, err = fmt.Fprintf(cmd.OutOrStdout(), "%s: %s rows, %s\n", path, rows, bytesText(size))
	return err
}

// exportFailed says what to do about the refusals of an export.
func exportFailed(err error) error {
	switch api.ErrorCode(err) {
	case "file_too_big":
		return fmt.Errorf("%w. Ask for a shorter period, or for figures with --interval", err)
	case "not_kept":
		return fmt.Errorf("%w (--interval, --start)", err)
	case "busy":
		return fmt.Errorf("%w. Try again in half a minute", err)
	}
	var refused *api.StatusError
	if errors.As(err, &refused) {
		reason, _ := refused.Reason()
		switch {
		case refused.Code == http.StatusGatewayTimeout:
			return errors.New("the proxy in front of OpenEdge stopped waiting for the file (504): ask for a shorter period or an interval, " +
				"or raise its read timeout for /api/history/export")
		case refused.Code == http.StatusForbidden && reason == "permission denied":
			return fmt.Errorf("%w. It needs can_export_data, which an administrator gives", err)
		}
	}
	if errors.Is(err, context.Canceled) {
		return errors.New("stopped: no file was written")
	}
	return err
}

// serverName is the name in the answer, without any directory it may carry.
func serverName(disposition, format string) string {
	if _, params, err := mime.ParseMediaType(disposition); err == nil {
		if name := filepath.Base(filepath.Clean("/" + params["filename"])); name != "/" && name != "." {
			return name
		}
	}
	return "history." + format
}

// saveStream writes to path what comes, through a file beside it: path never
// holds half a file.
func saveStream(path string, from io.Reader) (int64, error) {
	part := filepath.Join(filepath.Dir(path), fmt.Sprintf(".%s.%d.part", filepath.Base(path), os.Getpid()))
	f, err := os.Create(part) //nolint:gosec // the caller's own file
	if err != nil {
		return 0, fmt.Errorf("the file cannot be written: %w", err)
	}
	size, err := io.Copy(f, from)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(part, path)
	}
	if err != nil {
		_ = os.Remove(part)
		if errors.Is(err, context.Canceled) {
			return 0, errors.New("stopped: no file was written")
		}
		return 0, fmt.Errorf("the file was not received whole: %w", err)
	}
	return size, nil
}

func bytesText(n int64) string {
	switch {
	case n < 1000:
		return fmt.Sprintf("%d bytes", n)
	case n < 1000*1000:
		return fmt.Sprintf("%.1f kB", float64(n)/1000)
	}
	return fmt.Sprintf("%.1f MB", float64(n)/1e6)
}
