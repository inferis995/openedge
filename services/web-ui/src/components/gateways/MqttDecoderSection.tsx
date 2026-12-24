import { useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useQuery } from '@tanstack/react-query';
import { Loader2 } from '@/components/icons';
import { decodersApi, type DecoderTestResult, type PayloadEncoding } from '@/api/decoders';
import { Button } from '@/components/ui/button';
import { Field, FormError } from '@/components/ui/field';
import { Segmented } from '@/components/ui/filters';
import { Input } from '@/components/ui/input';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { Textarea } from '@/components/ui/textarea';
import { InfoTip } from '@/components/verticals/kit';
import { FormSection, NumberInput, ToggleList, ToggleRow } from './formParts';

export interface DecoderSettings {
    /** '' = no decoder: payloads are plain values or JSON. */
    decoder_preset: string;
    decoder_script: string;
    /** Minutes without data before the gateway's tags are marked bad; 0 = off. */
    stale_after_minutes: number;
    /** Run the alarm rules over every reading of a message, not only the newest. */
    alarms_on_history: boolean;
}

type Mode = 'none' | 'preset' | 'custom';

const modeOf = (s: DecoderSettings): Mode =>
    s.decoder_script.trim() ? 'custom' : s.decoder_preset ? 'preset' : 'none';

/** Flattens decoded values to "path = value" rows: the paths a tag reads. */
function flatten(v: unknown, prefix = '', out: [string, string][] = []): [string, string][] {
    if (v !== null && typeof v === 'object') {
        for (const [k, child] of Object.entries(v as Record<string, unknown>)) {
            flatten(child, prefix ? `${prefix}.${k}` : k, out);
        }
    } else {
        out.push([prefix, typeof v === 'number' ? String(Math.round(v * 1e6) / 1e6) : String(v)]);
    }
    return out;
}

/**
 * The payload decoder of an MQTT gateway.
 *
 * A device that does not send JSON (a binary or base64 frame, several
 * readings in one message) is read through a decoder: a shipped preset or a
 * JavaScript function. The test panel runs it on a pasted message, so the
 * keys a tag can read, and the time of every reading, are seen before the
 * gateway relies on it.
 */
export default function MqttDecoderSection({ value, onChange }: {
    value: DecoderSettings;
    onChange: (next: DecoderSettings) => void;
}) {
    const { t, i18n } = useTranslation();
    const { data: presets = [] } = useQuery({ queryKey: ['decoder-presets'], queryFn: decodersApi.presets, staleTime: Infinity });
    const mode = modeOf(value);
    const [topic, setTopic] = useState('');
    const [payload, setPayload] = useState('');
    const [encoding, setEncoding] = useState<PayloadEncoding>('text');
    const [result, setResult] = useState<DecoderTestResult | null>(null);
    const [testing, setTesting] = useState(false);

    const setMode = (m: Mode) => {
        if (m === 'none') onChange({ ...value, decoder_preset: '', decoder_script: '' });
        else if (m === 'preset') onChange({ ...value, decoder_preset: value.decoder_preset || presets[0]?.id || '', decoder_script: '' });
        else onChange({ ...value, decoder_script: value.decoder_script || presets.find(p => p.id === value.decoder_preset)?.script || 'function decode(msg) {\n  // msg.text, msg.bytes (Uint8Array), msg.topic\n  return [{ ts: Date.now(), values: {} }];\n}\n' });
    };

    const runTest = async () => {
        setTesting(true);
        setResult(null);
        try {
            setResult(await decodersApi.test({
                preset: mode === 'preset' ? value.decoder_preset : undefined,
                script: mode === 'custom' ? value.decoder_script : undefined,
                payload, payload_encoding: encoding, topic,
            }));
        } catch (e) {
            const ax = e as { response?: { data?: { error?: string } }; message?: string };
            setResult({ samples: [], error: ax.response?.data?.error ?? ax.message ?? 'error' });
        } finally {
            setTesting(false);
        }
    };

    const rows = useMemo(() => (result?.samples ?? []).map(s => ({
        time: new Date(s.ts).toLocaleString(i18n.language), values: flatten(s.values),
    })), [result, i18n.language]);

    return (
        <FormSection title={
            <span className="flex items-center gap-1">
                {t('decoder.title')}<InfoTip label={t('decoder.title')} className="font-normal">{t('decoder.hint')}</InfoTip>
            </span>
        }>
            <Segmented value={mode} onValueChange={setMode} label={t('decoder.mode')} className="[&>button]:flex-auto" options={[
                { value: 'none', label: t('decoder.mode_none') },
                { value: 'preset', label: t('decoder.mode_preset'), disabled: presets.length === 0 },
                { value: 'custom', label: t('decoder.mode_custom') },
            ]} />
            {mode === 'none' && <p className="text-xs text-muted-foreground">{t('decoder.mode_none_hint')}</p>}

            {mode === 'preset' && (
                <div className="flex flex-wrap items-end gap-2">
                    <Field label={t('decoder.preset')} htmlFor="decoder-preset" className="w-full sm:w-72">
                        <Select value={value.decoder_preset} onValueChange={(v) => onChange({ ...value, decoder_preset: v })}>
                            <SelectTrigger id="decoder-preset"><SelectValue /></SelectTrigger>
                            <SelectContent>
                                {presets.map(p => <SelectItem key={p.id} value={p.id}>{p.name}</SelectItem>)}
                            </SelectContent>
                        </Select>
                    </Field>
                    <Button type="button" variant="outline" onClick={() => setMode('custom')}>{t('decoder.customize')}</Button>
                </div>
            )}

            {mode === 'custom' && (
                <Field label={t('decoder.script')} htmlFor="decoder-script" hint={t('decoder.script_hint')}>
                    <Textarea id="decoder-script" className="min-h-[220px] font-mono text-xs" spellCheck={false}
                        value={value.decoder_script}
                        onChange={(e) => onChange({ ...value, decoder_script: e.target.value })} />
                </Field>
            )}

            {mode !== 'none' && (
                <>
                    <Field label={t('decoder.stale_after')} htmlFor="decoder-stale" hint={t('decoder.stale_after_hint')}>
                        <div className="w-40">
                            <NumberInput id="decoder-stale" min={0} unit="min" value={value.stale_after_minutes}
                                onChange={(e) => {
                                    const n = parseFloat(e.target.value);
                                    onChange({ ...value, stale_after_minutes: Number.isFinite(n) && n >= 0 ? n : 0 });
                                }} />
                        </div>
                    </Field>
                    <ToggleList>
                        <ToggleRow label={t('decoder.alarms_on_history')} hint={t('decoder.alarms_on_history_hint')}
                            checked={value.alarms_on_history} onChange={(v) => onChange({ ...value, alarms_on_history: v })} />
                    </ToggleList>
                    <div className="space-y-3">
                        <div>
                            <p className="text-sm font-medium">{t('decoder.test_title')}</p>
                            <p className="mt-0.5 text-xs text-muted-foreground">{t('decoder.tag_hint')}</p>
                        </div>
                        <div className="grid gap-3 sm:grid-cols-[minmax(0,1fr)_16rem]">
                            <Input placeholder={t('decoder.test_topic')} aria-label={t('decoder.test_topic')} value={topic} onChange={(e) => setTopic(e.target.value)} />
                            <Select value={encoding} onValueChange={(v) => setEncoding(v as PayloadEncoding)}>
                                <SelectTrigger aria-label={t('decoder.encoding')}><SelectValue /></SelectTrigger>
                                <SelectContent>
                                    <SelectItem value="text">{t('decoder.enc_text')}</SelectItem>
                                    <SelectItem value="hex">{t('decoder.enc_hex')}</SelectItem>
                                    <SelectItem value="base64">{t('decoder.enc_base64')}</SelectItem>
                                </SelectContent>
                            </Select>
                        </div>
                        <Textarea className="min-h-[80px] font-mono text-xs" spellCheck={false} aria-label={t('decoder.test_payload')}
                            placeholder={t('decoder.test_payload')} value={payload} onChange={(e) => setPayload(e.target.value)} />
                        <Button type="button" variant="outline" size="sm" disabled={testing || !payload.trim()} onClick={runTest}>
                            {testing && <Loader2 size={16} className="animate-spin" aria-hidden />} {t('decoder.test_run')}
                        </Button>
                        {result?.error && <FormError className="break-words">{result.error}</FormError>}
                        {result && !result.error && rows.length === 0 && <p className="text-sm text-muted-foreground">{t('decoder.test_empty')}</p>}
                        {rows.length > 0 && (
                            <div className="max-h-72 divide-y overflow-auto border-y text-sm">
                                {rows.map((r, i) => (
                                    <div key={i} className="py-2">
                                        <p className="mb-1 font-medium">{t('decoder.reading_at', { time: r.time })}</p>
                                        <div className="grid grid-cols-[auto_1fr] gap-x-6 gap-y-0.5">
                                            {r.values.map(([k, v]) => (
                                                <div key={k} className="contents">
                                                    <span className="font-mono text-xs leading-5 text-muted-foreground">{k}</span>
                                                    <span className="break-all">{v}</span>
                                                </div>
                                            ))}
                                        </div>
                                    </div>
                                ))}
                            </div>
                        )}
                        {result?.logs && result.logs.length > 0 && (
                            <pre className="max-h-32 overflow-auto rounded-md bg-muted p-2 font-mono text-xs">{result.logs.join('\n')}</pre>
                        )}
                    </div>
                </>
            )}
        </FormSection>
    );
}
