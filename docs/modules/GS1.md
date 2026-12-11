# GS1: GTIN, etichette dei lotti con QR code, scansione

OpenEdge identifica prodotti e lotti con gli standard GS1, così che
un'etichetta stampata in stabilimento sia letta da qualsiasi scanner GS1,
dal magazzino del cliente e dalla fotocamera di un telefono:

- un **articolo** dell'anagrafica porta il suo **GTIN** (l'EAN sulla
  confezione);
- un **lotto** porta la sua **data di produzione** e la sua **data di
  scadenza**;
- l'etichetta di un articolo o di un lotto contiene un **QR code GS1 Digital
  Link** e un **codice a barre GS1-128**, con il testo leggibile sotto;
- un codice GS1 scansionato (QR, GS1-128, GS1 DataMatrix o il testo tra
  parentesi) apre il lotto che indica.

Fa parte del modulo **Ordini di produzione** (articoli, impostazioni,
scansione) e di **Tracciabilità** (etichette dei lotti). Codice:
`internal/gs1` (lo standard), `internal/handlers/gs1.go` (l'API),
`services/web-ui/src/components/gs1`.

## GTIN sugli articoli

**Produzione › Articoli**, colonna e campo **GTIN (EAN)**. Un GTIN-8, -12
(UPC), -13 (EAN) o -14 è accettato con spazi o trattini; la cifra di
controllo è verificata (GS1 mod 10) ed è salvato su **14 cifre** con zeri
iniziali, come va nell'AI (01): `8012345678907` è salvato come
`08012345678907`. Un GTIN è unico nell'organizzazione (un altro articolo con
lo stesso è rifiutato, 409); un'altra organizzazione può usarlo. L'import CSV
degli articoli lo legge da una colonna `gtin`, `ean`, `barcode` o
`codice a barre`.

## Date sui lotti

`production_date` e `expiry_date` (YYYY-MM-DD) sono colonne di `lots`,
nell'API dei lotti (`/api/traceability/lots`), nel modulo del nuovo lotto e
nella finestra dell'etichetta. In modifica, una data omessa resta invariata e
`""` la cancella; una scadenza precedente alla data di produzione è
rifiutata.

## L'etichetta

`GET /api/articles/:id/gs1` (solo il GTIN) e
`GET /api/traceability/lots/:id/gs1` rispondono con:

| Campo | |
|---|---|
| `elements` | gli AI con i loro valori (le date anche come `date`, YYYY-MM-DD) |
| `hri` | il testo stampato sotto il codice a barre: `(01)08012345678907(11)261201(17)271231(10)L2612A` |
| `digital_link` | l'URI contenuto nel QR code: `https://id.gs1.org/01/08012345678907/10/L2612A?11=261201&17=271231` |
| `qr_png` | il QR code (data URL PNG, correzione d'errore M, zona di rispetto di 4 moduli) |
| `gs1_128_png` | il codice a barre GS1-128 (Code 128 con FNC1), oppure `gs1_128_error` quando i dati superano i 48 caratteri del simbolo |
| `article`, `lot` | ciò che l'etichetta identifica |
| `warnings` | ad es. un GTIN che non inizia con il prefisso aziendale |

`?format=qr` o `?format=gs1-128` restituisce solo il PNG (per il software di
una stampante di etichette). La pagina stampa un'etichetta da 100 × 60 mm.

L'etichetta di un lotto prende il GTIN dell'**articolo il cui codice è
l'item del lotto**; senza di esso è rifiutata (422) con il motivo. Il codice
lotto va nell'AI (10): al massimo 20 caratteri del set di caratteri GS1 82
(lettere, cifre e `!"%&'()*+,-./:;<=>?_`; niente spazi).

Gli elementi sono scritti con prima quelli a lunghezza fissa e il lotto per
ultimo, così che un GS1-128 non richieda separatori; un seriale (21) dopo il
lotto è separato da FNC1.

### Digital Link e il resolver

Il QR code contiene un URI **GS1 Digital Link**, la forma adottata da GS1 per
i QR code sui prodotti (standard GS1 Digital Link 1.x, i QR code della
transizione "Sunrise 2027"): la chiave primaria (01) e i suoi qualificatori
(22, 10, 21) nel percorso, gli altri AI come parametri di query ordinati per
AI. Ogni valore è codificato in percent-encoding, tranne i caratteri non
riservati.

Per impostazione predefinita punta al resolver di GS1 `https://id.gs1.org`,
che ogni app GS1 riconosce. **Impostazioni GS1** (nella pagina Articoli, per
gli amministratori) imposta:

- il **resolver**: un indirizzo https dell'azienda (senza query); il QR porta
  allora alla pagina prodotto dell'azienda, che legge il percorso;
- il **prefisso aziendale GS1** (da 4 a 12 cifre): un GTIN che non inizia con
  esso riceve un avviso sull'etichetta, non un errore (un rivenditore
  etichetta prodotti di altri).

`GET /api/gs1/settings`, `PUT /api/gs1/settings` (amministratori, registrato
nell'audit come `gs1.settings`); tabella `gs1_settings`.

## Scansione

`POST /api/gs1/parse {"code": "…"}` legge:

- un URI **Digital Link**, su qualsiasi dominio e dopo qualsiasi prefisso di
  percorso, anche con il GTIN più corto di 14 cifre e con i vecchi nomi brevi
  (`gtin`, `lot`, `ser`, `exp`, …);
- il **testo tra parentesi** `(01)…(10)…`, anche con una parentesi dentro un
  valore;
- la **stringa di elementi grezza** di un GS1-128, GS1 DataMatrix o GS1 QR
  così come la invia uno scanner: con o senza identificatore di simbologia
  (`]C1`, `]d2`, `]Q3`, `]e0`) e con GS (ASCII 29) dopo ogni campo a
  lunghezza variabile.

Ogni elemento è validato (lunghezze, cifre, set di caratteri, cifre di
controllo, date; il giorno `00` è l'ultimo giorno del mese e il secolo segue
la regola GS1: fino a 49 anni indietro e 50 avanti). La risposta contiene gli
elementi, `hri`, il Digital Link sul resolver di GS1, e l'**articolo**
dell'organizzazione con quel GTIN e il **lotto** con quel codice (quando il
modulo Tracciabilità è attivo).

In **Qualità › Tracciabilità** il campo **Scansiona un codice GS1** riceve
ciò che digita uno scanner in emulazione tastiera e, con Invio, apre il
lotto. Alcuni scanner perdono il carattere GS quando scrivono in un browser:
configurare lo scanner perché lo invii (spesso "FNC1 as GS" o "Ctrl+]"),
oppure scansionare il QR code, il cui Digital Link non richiede separatori.

## AI riconosciuti

`00` SSCC, `01` GTIN, `02` contenuto, `10` lotto, `11` data di produzione,
`13` data di confezionamento, `15` da consumarsi preferibilmente entro, `16`
da vendersi entro, `17` scadenza, `21` seriale, `22` CPV, `30` e `37`
quantità, `240` e `241` identificativi aggiuntivi, `254` estensione GLN,
`310n`–`316n` e `330n` misure, `400` ordine, `410` destinatario, `414` GLN,
`7003` ora di scadenza. Un codice con un altro AI è rifiutato anziché
indovinato: senza conoscerne la lunghezza il resto non può essere separato.

`gs1.SSCC` costruisce il codice a 18 cifre di un'unità logistica a partire
dal prefisso aziendale; le etichette SSCC per i pallet non sono ancora nelle
pagine.

## Non incluso

- Stampa di GS1 DataMatrix (il QR code e il GS1-128 coprono le etichette
  qui; un DataMatrix viene letto quando scansionato).
- Registrazione dei GTIN presso GS1 Italy: i codici sono dell'azienda,
  OpenEdge li verifica e li stampa.
