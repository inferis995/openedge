# GS1: GTIN, lot labels with QR codes, scanning

OpenEdge identifies products and lots with the GS1 standards, so that a
label printed in the plant is read by any GS1 scanner, by the customer's
warehouse and by a phone camera:

- an **article** of the item master carries its **GTIN** (the EAN on the
  pack);
- a **lot** carries its **production date** and **expiry date**;
- the label of an article or a lot holds a **GS1 Digital Link QR code** and a
  **GS1-128 barcode**, with the human readable text under them;
- a scanned GS1 code (QR, GS1-128, GS1 DataMatrix, or the text in brackets)
  opens the lot it names.

Part of the module **Ordini di produzione** (articles, settings, scanning)
and **Tracciabilità** (lot labels). Code: `internal/gs1` (the standard),
`internal/handlers/gs1.go` (the API), `services/web-ui/src/components/gs1`.

## GTIN on the articles

**Produzione › Articoli**, column and field **GTIN (EAN)**. A GTIN-8, -12
(UPC), -13 (EAN) or -14 is accepted with spaces or dashes; its check digit
is verified (GS1 mod 10) and it is stored on **14 digits** with leading
zeros, as it goes in AI (01): `8012345678907` is kept as `08012345678907`.
A GTIN is unique in the organization (another article with the same one is
refused, 409); another organization may use it. The CSV import of articles
reads it from a column `gtin`, `ean`, `barcode` or `codice a barre`.

## Dates on the lots

`production_date` and `expiry_date` (YYYY-MM-DD) are columns of `lots`, in
the API of the lots (`/api/traceability/lots`), in the new lot's form and in
the label's dialog. On a change, a date left out is kept and `""` clears it;
an expiry before the production date is refused.

## The label

`GET /api/articles/:id/gs1` (the GTIN alone) and
`GET /api/traceability/lots/:id/gs1` answer:

| Field | |
|---|---|
| `elements` | the AIs with their values (dates also as `date`, YYYY-MM-DD) |
| `hri` | the text printed under the barcode: `(01)08012345678907(11)261201(17)271231(10)L2612A` |
| `digital_link` | the URI the QR code carries: `https://id.gs1.org/01/08012345678907/10/L2612A?11=261201&17=271231` |
| `qr_png` | the QR code (PNG data URL, error correction M, quiet zone of 4 modules) |
| `gs1_128_png` | the GS1-128 barcode (Code 128 with FNC1), or `gs1_128_error` when the data passes the 48 characters of the symbol |
| `article`, `lot` | what the label names |
| `warnings` | e.g. a GTIN that does not begin with the company prefix |

`?format=qr` or `?format=gs1-128` answers the PNG alone (for a label
printer's software). The page prints a 100 × 60 mm label.

A lot's label takes the GTIN of **the article whose code is the lot's
item**; without one it is refused (422) with the reason. The lot code goes
in AI (10): at most 20 characters of the GS1 character set 82 (letters,
digits and `!"%&'()*+,-./:;<=>?_`; no spaces).

The elements are written with the fixed-length ones first and the lot
last, so that a GS1-128 needs no separator; a serial (21) after the lot is
separated by FNC1.

### Digital Link and the resolver

The QR code carries a **GS1 Digital Link** URI, the form GS1 adopted for QR
codes on products (GS1 Digital Link standard 1.x, the QR codes of the
"Sunrise 2027" transition): the primary key (01) and its qualifiers (22, 10,
21) in the path, the other AIs as query parameters ordered by AI. Every
value is percent-encoded except the unreserved characters.

By default it points to GS1's resolver `https://id.gs1.org`, which every
GS1 app understands. **Impostazioni GS1** (on the Articoli page,
administrators) sets:

- the **resolver**: an https address of the company (without query); the
  QR then leads to the company's product page, which reads the path;
- the **GS1 company prefix** (4 to 12 digits): a GTIN that does not begin
  with it gets a warning on its label, not an error (a reseller labels
  others' products).

`GET /api/gs1/settings`, `PUT /api/gs1/settings` (administrators,
audited as `gs1.settings`); table `gs1_settings`.

## Scanning

`POST /api/gs1/parse {"code": "…"}` reads:

- a **Digital Link** URI, on any domain and after any path prefix, with
  the GTIN shorter than 14 digits too and the old short names (`gtin`,
  `lot`, `ser`, `exp`, …);
- the **text in brackets** `(01)…(10)…`, a bracket inside a value too;
- the **raw element string** of a GS1-128, GS1 DataMatrix or GS1 QR as a
  scanner sends it: with or without its symbology identifier (`]C1`, `]d2`,
  `]Q3`, `]e0`) and with GS (ASCII 29) after each variable-length field.

Every element is validated (lengths, digits, character set, check digits,
dates; day `00` is the last day of the month, and the century follows the
GS1 rule: up to 49 years back and 50 ahead). The answer has the elements,
`hri`, the Digital Link on GS1's resolver, and the organization's
**article** with that GTIN and **lot** with that code (when the
Tracciabilità module is on).

On **Qualità › Tracciabilità** the field **Scansiona un codice GS1**
takes what a keyboard-wedge scanner types and, on Enter, opens the lot.
Some scanners drop the GS character when they type into a browser: set
the scanner to send it (often "FNC1 as GS" or "Ctrl+]"), or scan the QR
code, whose Digital Link needs no separator.

## AIs known

`00` SSCC, `01` GTIN, `02` content, `10` lot, `11` production date, `13`
packaging date, `15` best before, `16` sell by, `17` expiry, `21` serial,
`22` CPV, `30` and `37` count, `240` and `241` additional ids, `254` GLN
extension, `310n`–`316n` and `330n` measures, `400` order, `410` ship to,
`414` GLN, `7003` expiry time. A code with another AI is refused rather
than guessed: without its length the rest cannot be split.

`gs1.SSCC` builds the 18-digit code of a logistic unit from the company
prefix; SSCC labels for pallets are not in the pages yet.

## Not included

- GS1 DataMatrix printing (the QR code and the GS1-128 cover the labels
  here; a DataMatrix is read when scanned).
- Registering the GTINs with GS1 Italy: the codes are the company's, OpenEdge
  checks and prints them.
