"""Reads a report email the acceptance SMTP sink stored and prints what is in
it as JSON: recipients, subject, attachments, the rows of the Excel report
sheet (numbers as numbers), the PDF's text and the download links in the
body. Needs pypdf.

    python3 -I reportmail.py MESSAGE.eml
"""

import email
import email.policy
import io
import json
import re
import sys
import xml.etree.ElementTree as ET
import zipfile

NS = {"m": "http://schemas.openxmlformats.org/spreadsheetml/2006/main"}


def xlsx_rows(data):
    z = zipfile.ZipFile(io.BytesIO(data))
    shared = []
    if "xl/sharedStrings.xml" in z.namelist():
        for si in ET.fromstring(z.read("xl/sharedStrings.xml")).findall("m:si", NS):
            shared.append("".join(t.text or "" for t in si.iter("{%s}t" % NS["m"])))
    sheet = ET.fromstring(z.read("xl/worksheets/sheet1.xml"))
    rows = []
    for row in sheet.iter("{%s}row" % NS["m"]):
        out = []
        for c in row.findall("m:c", NS):
            # Place each cell by its reference: empty cells are not written.
            col = 0
            for ch in re.match(r"[A-Z]+", c.get("r")).group(0):
                col = col * 26 + ord(ch) - 64
            while len(out) < col - 1:
                out.append(None)
            v = c.find("m:v", NS)
            t = c.get("t")
            if t == "s" and v is not None:
                out.append(shared[int(v.text)])
            elif t == "inlineStr":
                out.append("".join(x.text or "" for x in c.iter("{%s}t" % NS["m"])))
            elif v is not None:
                out.append(float(v.text) if t in (None, "n") else v.text)
            else:
                out.append(None)
        rows.append(out)
    return rows


def pdf_text(data):
    import pypdf

    reader = pypdf.PdfReader(io.BytesIO(data))
    return "\n".join(p.extract_text() for p in reader.pages)


def main(path):
    with open(path, "rb") as f:
        msg = email.message_from_binary_file(f, policy=email.policy.default)
    out = {
        "envelope_to": [a.strip() for a in msg["X-Envelope-To"].split(",")],
        "to": str(msg["To"]),
        "subject": str(msg["Subject"]),
        "attachments": [],
        "links": [],
        "xlsx_rows": [],
        "pdf_text": "",
    }
    for part in msg.iter_attachments():
        data = part.get_payload(decode=True)
        name = part.get_filename()
        out["attachments"].append({"name": name, "type": part.get_content_type(), "size": len(data)})
        if name.endswith(".xlsx"):
            out["xlsx_rows"] = xlsx_rows(data)
        elif name.endswith(".pdf"):
            out["pdf_text"] = pdf_text(data)
    body = msg.get_body(preferencelist=("plain",))
    if body is not None:
        out["links"] = re.findall(r"https?://\S+/api/reports/download/\S+", body.get_content())
    json.dump(out, sys.stdout)


if __name__ == "__main__":
    main(sys.argv[1])
