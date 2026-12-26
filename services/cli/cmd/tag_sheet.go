package cmd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/ralph/industrial-edge-middleware/services/cli/internal/api"
)

// The tags of a gateway as a CSV or Excel sheet, out and in.

var (
	tagsImportApply bool
	tagExportFormat string
	tagExportOut    string
	tagExportEmpty  bool
)

var tagsImportCmd = &cobra.Command{
	Use:   "import <gateway-id> <file.csv|file.xlsx>",
	Short: "Import a tag sheet into a gateway (preview, then --apply)",
	Long: `Reads a CSV or Excel sheet (the format of the gateway's tag export) and
shows, row by row, what an import would do. Nothing is written without
--apply, and with --apply the whole file is written or none of it.

Columns: Name, Address and Type, plus any other setting of a tag. The headers
are those of "openedge tags export <gateway-id>", which writes them all, in
English or in Italian. A column left out changes nothing. Several tags can read
one MQTT topic: they are told apart by their JSON path.`,
	Args: cobra.ExactArgs(2),
	Run:  runTagsImport,
}

type sheetResult struct {
	Rows []struct {
		Line     int      `json:"line"`
		Alias    string   `json:"alias"`
		Action   string   `json:"action"`
		Changes  []string `json:"changes"`
		Problems []struct {
			Field string `json:"field"`
			Code  string `json:"code"`
			Value string `json:"value"`
		} `json:"problems"`
	} `json:"rows"`
	Problems  []map[string]interface{} `json:"problems"`
	Created   int                      `json:"created"`
	Updated   int                      `json:"updated"`
	Unchanged int                      `json:"unchanged"`
	Invalid   int                      `json:"invalid"`
	Applied   bool                     `json:"applied"`
}

// importSheet sends a CSV or Excel sheet for a gateway: only checked, unless
// apply.
func importSheet(c *api.Client, gateway int, name string, sheet []byte, apply bool) ([]byte, error) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("gateway_id", strconv.Itoa(gateway))
	_ = mw.WriteField("apply", strconv.FormatBool(apply))
	fw, err := mw.CreateFormFile("file", name)
	if err != nil {
		return nil, err
	}
	_, _ = fw.Write(sheet)
	_ = mw.Close()
	return c.Do("POST", "/api/tags/import/file", buf.Bytes(), mw.FormDataContentType())
}

func runTagsImport(cmd *cobra.Command, args []string) {
	file, err := os.ReadFile(args[1])
	if err != nil {
		PrintError("%v", err)
	}
	data, err := importSheet(GetClient(), gatewayID(args[0]), filepath.Base(args[1]), file, tagsImportApply)
	if err != nil {
		PrintError("%v", err)
	}
	if flagJSON {
		printIndented(data)
		return
	}
	var res sheetResult
	if err := json.Unmarshal(data, &res); err != nil {
		PrintError("unexpected answer: %v", err)
	}
	for _, p := range res.Problems {
		PrintWarning("sheet: %v %v", p["code"], p["value"])
	}
	for _, r := range res.Rows {
		for _, p := range r.Problems {
			PrintWarning("line %d (%s): %s %s %s", r.Line, r.Alias, p.Field, p.Code, p.Value)
		}
		if r.Action == "update" {
			fmt.Printf("line %d (%s): changes %s\n", r.Line, r.Alias, strings.Join(r.Changes, ", "))
		}
	}
	fmt.Printf("create %d · update %d · unchanged %d · invalid %d\n", res.Created, res.Updated, res.Unchanged, res.Invalid)
	switch {
	case res.Applied:
		PrintSuccess("Imported")
	case res.Invalid > 0 || len(res.Problems) > 0:
		PrintError("nothing imported: fix the rows above")
	case tagsImportApply:
		PrintSuccess("Nothing to change")
	default:
		fmt.Println("Preview only: run again with --apply to write it.")
	}
}

// exportSheet is the tags of a gateway as csv or xlsx, or with template only the
// headers and four examples.
func exportSheet(c *api.Client, gateway int, format string, template bool) ([]byte, error) {
	path := "/api/tags/export"
	if template {
		path = "/api/tags/import/template"
	}
	return c.RawGet(fmt.Sprintf("%s?gateway_id=%d&format=%s&lang=en", path, gateway, format))
}

var tagsExportCmd = &cobra.Command{
	Use:   "export <gateway-id>",
	Short: "Save a gateway's tags as a sheet, to change and import again",
	Long: `Writes the tags of a gateway with all their settings, in the format "tags
import" reads. --template writes only the headers and four examples with the
addresses of the gateway's protocol.

  openedge tags export 3 --out tags.xlsx
  openedge tags export 3 --template --out tags.csv`,
	Args: cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		format := tagExportFormat
		if format == "" {
			format = "csv"
			if strings.HasSuffix(strings.ToLower(tagExportOut), ".xlsx") {
				format = "xlsx"
			}
		}
		if tagExportOut == "" && format != "csv" {
			PrintError("say where to write it: --out tags.%s", format)
		}
		sheet, err := exportSheet(GetClient(), gatewayID(args[0]), format, tagExportEmpty)
		if err != nil {
			PrintError("%v", err)
		}
		if tagExportOut == "" {
			_, _ = os.Stdout.Write(sheet)
			return
		}
		if err := os.WriteFile(tagExportOut, sheet, 0o600); err != nil {
			PrintError("%v", err)
		}
		PrintSuccess("Saved %s", tagExportOut)
	},
}

func init() {
	tagsImportCmd.Flags().BoolVar(&tagsImportApply, "apply", false, "Write the sheet (default: preview only)")
	tagsExportCmd.Flags().StringVar(&tagExportFormat, "format", "", "csv or xlsx (default: from the name of --out, or csv)")
	tagsExportCmd.Flags().StringVar(&tagExportOut, "out", "", "The file to write (default: the screen, for csv)")
	tagsExportCmd.Flags().BoolVar(&tagExportEmpty, "template", false, "Only the headers and four example rows")
	tagsCmd.AddCommand(tagsImportCmd, tagsExportCmd)
}
