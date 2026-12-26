import { useEffect, useMemo, useRef } from 'react';
import type { LiveValue } from './SynopticWidget';

export interface HtmlBinding {
    prop: string;
    tagId: number | null;
    /** The page may command this tag: an assignment (cwidget.x = v) or
     *  cwidget.write('x', v) becomes a write, after the operator confirms. */
    writable?: boolean;
}

/** What the page can ask the platform to do with a bound tag. */
export type HtmlCommand = { kind: 'write'; value: unknown } | { kind: 'release' };

export interface HtmlCommandResult {
    ok: boolean;
    message: string;
}

/**
 * What the page can read or do beyond the live values: the history of a bound
 * tag, the alarms of its bound tags, and acknowledging one of them. The
 * widget checks that every property named is bound before asking; the page
 * decides how to show the result (see htmlRequests.ts for the shapes).
 */
export type HtmlRequest =
    | { kind: 'history'; binding: HtmlBinding; options: unknown }
    | { kind: 'alarms'; bindings: HtmlBinding[] }
    | { kind: 'ack'; bindings: HtmlBinding[]; alarmId: number; comment: string };

export interface HtmlRequestResult {
    ok: boolean;
    message: string;
    data?: unknown;
}

/** Names the bridge uses for itself: never offered as custom properties. */
export const RESERVED_PROPS = new Set(['alarms']);

/** Per-property state passed with the value. */
export interface HtmlPropMeta {
    /** good, uncertain or bad (fault, out of service, no communication). */
    q: 'good' | 'uncertain' | 'bad' | null;
    /** The tag's alarm: active, acknowledged, or none. */
    alarm: 'active' | 'acknowledged' | null;
    /** The value's name (a state text: "Comfort", "Running"), if it has one. */
    text: string | null;
    /** Unix seconds of the sample. */
    ts: number | null;
}

// The bridge injected into every imported page. It speaks the AVEVA custom-
// widget dialect (`cwidget.on(prop, cb)` + `cwidget[prop]` reads, assignment
// to write) so pages authored for AVEVA run unchanged: the AVEVA <script src>
// tags are stripped on import and this shim takes their place, fed by
// postMessage from React. Beyond AVEVA it offers each property's quality,
// alarm state and state text, and explicit write/release returning a promise.
//
// An assignment or a write reaches the plant only for a property the
// designer marked writable, and only after the operator confirms it in the
// platform's own dialog; the page itself cannot bypass either.
const BRIDGE_JS = `
(function () {
  var listeners = {};
  var store = {};
  var meta = {};
  var writable = {};
  var pending = {};
  var requests = {};
  var seq = 0;
  function fire(name) {
    var cbs = listeners[name] || [];
    for (var i = 0; i < cbs.length; i++) { try { cbs[i](name); } catch (e) {} }
  }
  function command(kind, prop, value) {
    return new Promise(function (resolve) {
      var id = ++seq;
      pending[id] = resolve;
      window.parent.postMessage({ type: 'oe-command', id: id, kind: kind, prop: String(prop), value: value }, '*');
    });
  }
  function request(kind, args) {
    return new Promise(function (resolve) {
      var id = ++seq;
      requests[id] = resolve;
      window.parent.postMessage({ type: 'oe-request', id: id, kind: kind, args: args }, '*');
    });
  }
  // history and alarms give the data, or fail with the platform's message;
  // ack answers {ok, message} like write.
  function data(kind, args) {
    return request(kind, args).then(function (r) {
      if (!r.ok) throw new Error(r.message || kind + ' failed');
      return r.data;
    });
  }
  function m(prop) { return meta[prop] || {}; }
  var cw = {
    on: function (name, cb) { (listeners[name] = listeners[name] || []).push(cb); },
    off: function (name, cb) {
      listeners[name] = (listeners[name] || []).filter(function (f) { return f !== cb; });
    },
    write: function (prop, value) { return command('write', prop, value); },
    release: function (prop) { return command('release', prop); },
    quality: function (prop) { return m(prop).q || null; },
    alarm: function (prop) { return m(prop).alarm || null; },
    text: function (prop) { return m(prop).text || null; },
    timestamp: function (prop) { return m(prop).ts || null; },
    writable: function (prop) { return !!writable[prop]; },
    history: function (prop, opts) { return data('history', { prop: String(prop), options: opts || {} }); },
    alarms: function (prop) { return data('alarms', { prop: prop == null ? null : String(prop) }); },
    ack: function (alarmId, comment) {
      return request('ack', { id: Number(alarmId), comment: comment == null ? '' : String(comment) })
        .then(function (r) { return { ok: !!r.ok, message: String(r.message || '') }; });
    },
  };
  window.cwidget = new Proxy(cw, {
    get: function (t, k) {
      if (k in t) return t[k];
      return store[k];
    },
    set: function (t, k, v) {
      if (writable[k]) {
        // AVEVA semantics: assigning a bound property writes the tag. The
        // value shown changes when the plant reports it, not before.
        command('write', k, v);
        return true;
      }
      store[k] = v;
      fire(k);
      return true;
    },
  });
  window.addEventListener('message', function (e) {
    var d = e.data;
    if (!d) return;
    if (d.type === 'oe-command-result') {
      var r = pending[d.id];
      delete pending[d.id];
      if (r) r({ ok: !!d.ok, message: String(d.message || '') });
      return;
    }
    if (d.type === 'oe-request-result') {
      var q = requests[d.id];
      delete requests[d.id];
      if (q) q({ ok: !!d.ok, message: String(d.message || ''), data: d.data });
      return;
    }
    if (d.type === 'oe-alarms-changed') { fire('alarms'); return; }
    if (d.type !== 'oe-values') return;
    writable = d.writable || {};
    var vals = d.values || {};
    var metas = d.meta || {};
    var fired = {};
    for (var p in metas) {
      if (JSON.stringify(meta[p] || null) !== JSON.stringify(metas[p])) fired[p] = true;
      meta[p] = metas[p];
    }
    for (var k in vals) {
      if (store[k] !== vals[k]) fired[k] = true;
      store[k] = vals[k];
    }
    for (var f in fired) fire(f);
  });
  window.parent.postMessage({ type: 'oe-ready' }, '*');
})();
`;

// AVEVA runtime scripts (proxy.js / MASvrHelper.js): provided by the bridge.
const AVEVA_SCRIPT_RE = /<script[^>]+src=["'][^"']*resources\/apis\/[^"']*["'][^>]*>\s*<\/script>\s*/gi;

export function sanitizeImportedHtml(raw: string): string {
    // Until nothing is left: taking one out can bring the halves of another together.
    let page = raw;
    for (let before = ''; before !== page;) {
        before = page;
        page = page.replace(AVEVA_SCRIPT_RE, '');
    }
    return page;
}

// Custom-property names the page expects. Declared first via
// <meta name="oe-props" content="pressione1, batteria, ts"> (or an
// <!-- oe-props: ... --> comment), then anything the code reads through
// cwidget.on('x') / cwidget['x']. The editor offers them for tag binding.
export function extractProps(source: string): string[] {
    const out = new Set<string>();
    const meta = source.match(/<meta[^>]+name=["']oe-props["'][^>]*content=["']([^"']*)["']/i);
    const comment = !meta && source.match(/<!--\s*oe-props\s*:\s*([^-]*)-->/i);
    const declared = (meta && meta[1]) || (comment && comment[1]) || '';
    if (declared) {
        for (const name of declared.split(',')) {
            const n = name.trim();
            if (/^[A-Za-z_]\w*$/.test(n) && !RESERVED_PROPS.has(n)) out.add(n);
        }
    }
    const re = /cwidget\s*(?:\.on\s*\(\s*|\[\s*)['"]([A-Za-z_]\w*)['"]/g;
    let m: RegExpExecArray | null;
    while ((m = re.exec(source)) !== null) if (!RESERVED_PROPS.has(m[1])) out.add(m[1]);
    return [...out];
}

/** The page as it runs in the frame: the source with the bridge added. */
export function buildSrcDoc(source: string): string {
    const bridge = `<script>${BRIDGE_JS}</script>`;
    if (/<\/body\s*>/i.test(source)) return source.replace(/<\/body\s*>/i, `${bridge}</body>`);
    return `${source}\n${bridge}`;
}

/** The name of a value from a tag's value labels: true/false read as 1/0. */
export function valueLabel(labels: Record<string, string> | null | undefined, value: unknown): string | null {
    if (!labels || value === null || value === undefined) return null;
    const key = typeof value === 'boolean' ? (value ? '1' : '0') : String(value);
    return labels[key] ?? null;
}

function qualityName(q: number | undefined): HtmlPropMeta['q'] {
    if (q === undefined || q === null) return null;
    if (q >= 2) return 'bad';
    return q === 1 ? 'uncertain' : 'good';
}

/** The values and per-property states a page receives. */
export function bridgePayload(
    bindings: HtmlBinding[],
    tsProp: string | undefined,
    liveMap: Map<number, LiveValue> | undefined,
    alarms: Map<number, string> | undefined,
    labels: Map<number, Record<string, string> | undefined> | undefined,
): { values: Record<string, unknown>; meta: Record<string, HtmlPropMeta>; writable: Record<string, boolean> } {
    const values: Record<string, unknown> = {};
    const meta: Record<string, HtmlPropMeta> = {};
    const writable: Record<string, boolean> = {};
    let newest = 0;
    for (const b of bindings) {
        if (b.tagId == null) continue;
        if (b.writable) writable[b.prop] = true;
        const lv = liveMap?.get(b.tagId);
        if (lv?.value !== undefined && lv?.value !== null) values[b.prop] = lv.value;
        if (lv?.timestamp && lv.timestamp > newest) newest = lv.timestamp;
        const st = alarms?.get(b.tagId);
        meta[b.prop] = {
            q: qualityName(lv?.quality),
            alarm: st === 'ACTIVE' ? 'active' : st === 'ACKNOWLEDGED' ? 'acknowledged' : null,
            text: valueLabel(labels?.get(b.tagId), lv?.value),
            ts: lv?.timestamp ? Math.floor(lv.timestamp / 1000) : null,
        };
    }
    if (tsProp && newest > 0) values[tsProp] = Math.floor(newest / 1000);
    return { values, meta, writable };
}

/**
 * A page's request checked against the widget's bindings: only a bound
 * property's history, only the alarms of bound tags. Returns the request to
 * carry out, or the message to answer the page with.
 */
export function resolveRequest(
    kind: unknown,
    args: unknown,
    bindings: HtmlBinding[],
): HtmlRequest | string {
    const bound = bindings.filter(b => b.tagId != null);
    const a = (args && typeof args === 'object' ? args : {}) as Record<string, unknown>;
    const find = (prop: unknown) => bound.find(b => b.prop === prop);
    switch (kind) {
        case 'history': {
            const b = find(a.prop);
            if (!b) return `property ${String(a.prop)} is not bound to a tag`;
            return { kind: 'history', binding: b, options: a.options };
        }
        case 'alarms': {
            if (a.prop == null) return { kind: 'alarms', bindings: bound };
            const b = find(a.prop);
            if (!b) return `property ${String(a.prop)} is not bound to a tag`;
            return { kind: 'alarms', bindings: [b] };
        }
        case 'ack': {
            const id = Number(a.id);
            if (!Number.isInteger(id) || id <= 0) return `${String(a.id)} is not an alarm id`;
            return { kind: 'ack', bindings: bound, alarmId: id, comment: typeof a.comment === 'string' ? a.comment : '' };
        }
        default:
            return `unknown request ${String(kind)}`;
    }
}

/** What changes when an alarm of a bound tag changes: the page is told then. */
export function alarmSignature(bindings: HtmlBinding[], alarms: Map<number, string> | undefined, revision: number): string {
    const ids = [...new Set(bindings.map(b => b.tagId).filter((t): t is number => t != null))].sort((x, y) => x - y);
    return `${revision}|` + ids.map(id => `${id}:${alarms?.get(id) ?? ''}`).join(',');
}

export default function HtmlWidget({
    htmlSource,
    bindings,
    tsProp,
    liveMap,
    alarms,
    labels,
    onCommand,
    onRequest,
    alarmRevision = 0,
    title,
}: {
    htmlSource?: string;
    bindings?: HtmlBinding[];
    tsProp?: string;
    liveMap?: Map<number, LiveValue>;
    /** Active alarms by tag: ACTIVE or ACKNOWLEDGED. */
    alarms?: Map<number, string>;
    /** Value labels by tag. */
    labels?: Map<number, Record<string, string> | undefined>;
    /** Carries out a page's command (after the operator confirms). Absent
     *  in the editor and in previews: commands are then refused. */
    onCommand?: (binding: HtmlBinding, command: HtmlCommand) => Promise<HtmlCommandResult>;
    /** Answers the page's history, alarm and acknowledge requests. Absent
     *  in the editor and in previews: they are then refused. */
    onRequest?: (request: HtmlRequest) => Promise<HtmlRequestResult>;
    /** Bumped by the viewer whenever an alarm of the page changes, also when
     *  the ACTIVE/ACKNOWLEDGED map alone would not show it (back to normal
     *  unacknowledged, shelved, a new occurrence). */
    alarmRevision?: number;
    title?: string;
}) {
    const frameRef = useRef<HTMLIFrameElement>(null);

    const srcDoc = useMemo(
        () => (htmlSource ? buildSrcDoc(htmlSource) : null),
        [htmlSource],
    );

    const payload = useMemo(
        () => bridgePayload(bindings ?? [], tsProp, liveMap, alarms, labels),
        [bindings, tsProp, liveMap, alarms, labels],
    );

    const srcDocRef = useRef(srcDoc);
    useEffect(() => { srcDocRef.current = srcDoc; });
    const payloadRef = useRef(payload);
    useEffect(() => { payloadRef.current = payload; });
    const post = (msg: unknown) => frameRef.current?.contentWindow?.postMessage(msg, '*');

    useEffect(() => {
        post({ type: 'oe-values', ...payload });
    }, [payload, srcDoc]);

    // cwidget.on('alarms', cb): told when an alarm of a bound tag changes, so
    // the page can read cwidget.alarms() again. Not on the first render: the
    // page asks once when it opens.
    const signature = useMemo(
        () => alarmSignature(bindings ?? [], alarms, alarmRevision),
        [bindings, alarms, alarmRevision],
    );
    const lastSignature = useRef(signature);
    useEffect(() => {
        if (lastSignature.current === signature) return;
        lastSignature.current = signature;
        post({ type: 'oe-alarms-changed' });
    }, [signature]);

    // The frame drops messages posted before it finishes loading (and the
    // bridge announces itself with oe-ready): resend on both, so values
    // already held are never lost on first open. Commands from the page are
    // taken only from this widget's own frame, and only for a bound property.
    const commandRef = useRef(onCommand);
    useEffect(() => { commandRef.current = onCommand; });
    const requestRef = useRef(onRequest);
    useEffect(() => { requestRef.current = onRequest; });
    const bindingsRef = useRef(bindings);
    useEffect(() => { bindingsRef.current = bindings; });
    useEffect(() => {
        const onMsg = (e: MessageEvent) => {
            if (e.source !== frameRef.current?.contentWindow) return;
            // The empty frame has loaded: give it the page to show.
            if (e.data?.type === 'oe-frame-ready') {
                post({ type: 'oe-document', html: srcDocRef.current });
                return;
            }
            if (e.data?.type === 'oe-ready') {
                post({ type: 'oe-values', ...payloadRef.current });
                return;
            }
            if (e.data?.type === 'oe-request') {
                const { id, kind, args } = e.data as { id: number; kind: unknown; args: unknown };
                const answer = (r: HtmlRequestResult) => post({ type: 'oe-request-result', id, ...r });
                const handle = requestRef.current;
                if (!handle) return answer({ ok: false, message: 'not available here' });
                const req = resolveRequest(kind, args, bindingsRef.current ?? []);
                if (typeof req === 'string') return answer({ ok: false, message: req });
                handle(req).then(answer, (err: unknown) => answer({ ok: false, message: String(err) }));
                return;
            }
            if (e.data?.type !== 'oe-command') return;
            const { id, kind, prop, value } = e.data as { id: number; kind: string; prop: string; value: unknown };
            const reply = (r: HtmlCommandResult) => post({ type: 'oe-command-result', id, ...r });
            const binding = (bindingsRef.current ?? []).find(b => b.prop === prop);
            const run = commandRef.current;
            if (!run) return reply({ ok: false, message: 'commands are not available here' });
            if (!binding || binding.tagId == null) return reply({ ok: false, message: `property ${prop} is not bound to a tag` });
            if (!binding.writable) return reply({ ok: false, message: `property ${prop} is not writable` });
            if (kind !== 'write' && kind !== 'release') return reply({ ok: false, message: `unknown command ${kind}` });
            const cmd: HtmlCommand = kind === 'write' ? { kind: 'write', value } : { kind: 'release' };
            run(binding, cmd).then(reply, (err: unknown) => reply({ ok: false, message: String(err) }));
        };
        window.addEventListener('message', onMsg);
        return () => window.removeEventListener('message', onMsg);
    }, []);


    if (!srcDoc) {
        return (
            <div className="w-full h-full flex items-center justify-center rounded-md border border-dashed border-input text-xs text-muted-foreground px-3 text-center">
                {title ?? 'HTML'}
            </div>
        );
    }
    return (
        <iframe
            // A new page needs a new frame: the one shown has replaced the
            // empty page that asked for it.
            key={srcDoc}
            ref={frameRef}
            title={title ?? 'HTML widget'}
            className="w-full h-full rounded-md border-0 bg-white"
            sandbox="allow-scripts"
            // Not srcdoc: it would inherit the application's Content-Security-
            // Policy, which refuses the inline scripts these pages are made of.
            src="/widget-frame.html"
            onLoad={() => post({ type: 'oe-values', ...payloadRef.current })}
        />
    );
}
