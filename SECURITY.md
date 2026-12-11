# Security policy

OpenEdge runs in plants: it reads PLCs and can write to them. A vulnerability
here can move a valve. This page says which versions receive security fixes,
how to tell us about a vulnerability, what happens next and how fast, and how
customers hear about it.

Releases, channels and how to verify what you install: [docs/development/RELEASES.md](docs/development/RELEASES.md).

## Supported versions

| Channel | What it is | Security fixes |
|---|---|---|
| `stable` | The newest release, published roughly monthly | Until the next `stable` release; upgrade to receive them |
| `lts` | A release marked long-term support, for on-prem installations that cannot follow the monthly cadence | **12 months** from the LTS release, as patch releases on the same `X.Y` line (`:X.Y-lts`) |
| anything else | Older `stable` releases, pre-releases (`-rc.N`), master builds (`:sha-…`) | None: upgrade to `stable` or the current `lts` |

A fix lands on `master` first, ships in the next `stable` release (or a patch
release, if it cannot wait), and is backported to every LTS line still inside
its 12 months.

The list of LTS lines and their end dates is kept in
[docs/development/RELEASES.md](docs/development/RELEASES.md#lts-lines).

> **Support period under the Cyber Resilience Act.** Regulation (EU)
> 2024/2847 asks a manufacturer to declare a support period that reflects how
> long the product is expected to be used, in principle at least five years
> (Art. 13(8)), and to keep each security update available for at least ten
> years after it is issued (Art. 13(9)). The 12-month LTS window above is the
> current engineering policy, not that declaration: the support period per
> product and contract will be fixed before the Act's main obligations apply
> (11 December 2027).

## Reporting a vulnerability

**Do not open a public issue, pull request or discussion.**

Report it privately through GitHub:
**[Security → Report a vulnerability](https://github.com/inferis995/openedge/security/advisories/new)**
(private vulnerability reporting). Only the maintainers see it.

Please include, as far as you can:

- the version (`openedge version`, `GET /api/system/version`, or the image tag);
- the component (core-api, web UI, driver-manager, a driver, the historian,
  the edge installer, the CLI/MCP server) and the deployment (on-prem, cloud
  overlay, edge box);
- what an attacker needs (network position, an account, which role) and what
  they get;
- steps or a proof of concept; logs with secrets removed.

If you cannot use GitHub, ask through any public channel for a private
contact, without details, and we will give you one.

We do not take legal action against good-faith research that respects this
policy: test only installations you own or are authorised to test, never a
customer's plant; do not access, change or keep other people's data beyond
what proves the issue; stop and tell us if you reach production equipment.

## What happens next, and how fast

| Step | Target |
|---|---|
| Acknowledgement of your report | **72 hours** |
| First assessment: confirmed or not, severity (CVSS v3.1/v4.0), affected versions | 7 days |
| Fix released for a **critical** vulnerability (CVSS ≥ 9.0, or actively exploited) | **≤ 14 days** from confirmation |
| Fix released for a high one (7.0–8.9) | ≤ 30 days |
| Medium and low | the next scheduled `stable` release |

When a fix needs longer, for instance because it changes how drivers talk to
PLCs, we tell you why and publish a mitigation in the advisory first.

We keep you informed at each step, credit you in the advisory unless you ask
us not to, and agree the publication date with you.

## Coordinated disclosure

- The default embargo is **90 days** from the report, or the release of the
  fix if that comes first. We may ask to extend it once, with a reason; we
  publish earlier if the vulnerability is being exploited.
- The advisory and the fixed release are published together. The advisory
  is a GitHub Security Advisory (GHSA) on this repository, with a CVE
  requested through GitHub as CNA.
- The fixed release's CHANGELOG `### Security` section links the advisory.

## Customer advisories

When a fix ships, customers are told what is affected and what to do:

1. **GitHub Security Advisory** on this repository: affected and fixed
   versions, severity, workarounds, credit.
2. **Release notes** (GitHub release and CHANGELOG): the `### Security`
   entry, in the release that fixes it and in each LTS patch release.
3. **Direct notice** to customers with a support contract, at their
   registered security contact, **before** public disclosure where the embargo
   allows it, so on-prem and LTS installations can schedule the update; and
   without undue delay to all users when the vulnerability is actively
   exploited (see below).
4. The fixed images are signed and come with SBOMs, so a customer can check
   both what they install and whether a component they track is affected
   ([docs/development/RELEASES.md](docs/development/RELEASES.md#verifying-a-release)).

## Actively exploited vulnerabilities and severe incidents (Cyber Resilience Act)

Regulation (EU) 2024/2847 (Cyber Resilience Act), Article 14, requires the
manufacturer of a product with digital elements to notify **actively
exploited vulnerabilities** and **severe incidents having an impact on the
security of the product**. The reporting obligations apply from
**11 September 2026**; the rest of the regulation from 11 December 2027.

Notifications go **simultaneously** to the CSIRT designated as coordinator in
the Member State of the manufacturer's main establishment, and to ENISA,
through the **single reporting platform** run by ENISA (Art. 16). The
regulation's timeline, counted from the moment the manufacturer **becomes
aware**:

| | Actively exploited vulnerability | Severe incident |
|---|---|---|
| Early warning | **24 hours** — which Member States the product is made available in | **24 hours** — including whether it is suspected to be caused by unlawful or malicious acts |
| Notification | **72 hours** — the product, the nature of the exploit and of the vulnerability, corrective or mitigating measures taken and that users can take, how sensitive the information is | **72 hours** — the nature of the incident, an initial assessment, corrective or mitigating measures |
| Final report | within **14 days** after a corrective or mitigating measure is available | within **one month** after the incident notification |

Our procedure:

1. **Become aware → open an incident.** Whoever learns that a vulnerability
   in OpenEdge is being exploited (a report, a customer, threat intelligence,
   our own telemetry) opens a private GitHub Security Advisory at once and
   names an owner. The time of awareness is recorded in it: the 24-hour clock
   starts there.
2. **Within 24 hours: early warning** on the ENISA single reporting platform,
   to the coordinating CSIRT (Italy: CSIRT Italia, at the Agenzia per la
   Cybersicurezza Nazionale), with the Member States where affected
   installations are known.
3. **Within 72 hours: notification**, with the details above, and
   **inform the affected users** of the vulnerability and of the mitigations
   they can apply, without undue delay (Art. 14(8)): direct notice to
   customers, and a public advisory if a mitigation exists.
4. **Fix** on the critical timeline (≤ 14 days), backported to every
   supported LTS line; signed release; advisory published.
5. **Within 14 days of the fix being available: final report** — description,
   severity and impact, the actor if known, the security update or other
   measures.
6. **Afterwards:** a post-incident review in the advisory's private thread;
   what changed in code, tests and this procedure.

A vulnerability reported to us that is **not** known to be exploited follows
the coordinated-disclosure process above; the CRA's 24/72-hour notification
does not apply to it, but it is fixed and disclosed on the same timelines.

Components we did not write (Go modules, npm packages, base images) are
tracked through the SBOMs published with each release and the scans described
in [docs/development/DEPENDENCY-SECURITY.md](docs/development/DEPENDENCY-SECURITY.md). A
vulnerability we find in one of them is reported to its maintainers as well
(Art. 13(6)).

This section is our reading of the regulation, for engineering. It is not
legal advice; the text of Regulation (EU) 2024/2847 and the guidance ENISA
publishes take precedence.

## Audit trail integrity and electronic signatures

The audit trail is tamper-evident: the database chains every record of an
organization to the one before with a SHA-256 hash and refuses `UPDATE`,
`DELETE` and `TRUNCATE` on it; a verification job finds the first broken
link, and a signed anchor of each chain's head is written outside the
database every day. Electronic signatures require the signer's password
(and MFA code) at every signature, and are never accepted from the MCP
server, an API key or a delegated OAuth token. A way to alter the trail
without the verification noticing, or to make a signature without a person
re-authenticating, is a vulnerability: report it as above. How it works,
what it protects against and what it does not (a database superuser can
still disable the triggers — which the verification and the anchors are
there to detect): [docs/modules/COMPLIANCE.md](docs/modules/COMPLIANCE.md).
