import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Braces } from '@/components/icons';
import { CCP_KINDS, type CCP, type CCPKind } from '@/api/compliance';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Switch } from '@/components/ui/switch';
import { Textarea } from '@/components/ui/textarea';
import { TagSelect } from '@/components/mes/common';
import { NativeSelect } from '@/components/ui/native-select';
import { CCP_PRESETS, CCP_UNITS, limitsSentence, numOrNull } from '@/lib/haccp';

/** A number field that lets one type "-", "4," on the way to a number; empty is null. */
function NumberInput({ value, onChange, invalid, ...rest }: { value: number | null; onChange: (v: number | null) => void; invalid?: boolean; id: string; className?: string; placeholder?: string }) {
    const [text, setText] = useState(value == null ? '' : String(value));
    // Follow a value set from outside (a preset) unless it is what the text already says.
    if (numOrNull(text) !== value && !(text.trim() === '-' && value == null)) setText(value == null ? '' : String(value));
    return <Input {...rest} inputMode="decimal" aria-invalid={invalid} value={text} onChange={(e) => { setText(e.target.value); onChange(numOrNull(e.target.value)); }} />;
}

/**
 * A critical control point as a form a quality manager fills without help:
 * what is controlled and where, the critical limits with their unit (and
 * the usual ones for the kind of point), how it is monitored, the planned
 * corrective action. The raw record stays under "Avanzate".
 */
export default function CcpForm({ value, onChange }: { value: Partial<CCP>; onChange: (c: Partial<CCP>) => void }) {
    const { t } = useTranslation();
    const [advanced, setAdvanced] = useState(false);
    const [json, setJson] = useState('');
    const [jsonError, setJsonError] = useState('');
    const set = (p: Partial<CCP>) => onChange({ ...value, ...p });
    const unit = value.unit ?? '';
    const preset = value.kind ? CCP_PRESETS[value.kind] : undefined;
    const manual = !value.tag_id;
    const invalidRange = value.limit_min != null && value.limit_max != null && value.limit_min > value.limit_max;
    const noLimit = value.limit_min == null && value.limit_max == null;

    if (advanced) {
        return (
            <div className="space-y-2">
                <div className="flex items-center justify-between gap-2">
                    <p className="text-xs text-muted-foreground">{t('vx.advanced_hint')}</p>
                    <Button type="button" variant="outline" size="sm" disabled={!!jsonError} onClick={() => setAdvanced(false)}>{t('vx.show_form')}</Button>
                </div>
                <Textarea rows={16} className="font-mono text-xs" aria-label="JSON" value={json} onChange={(e) => {
                    setJson(e.target.value);
                    try {
                        onChange(JSON.parse(e.target.value) as Partial<CCP>);
                        setJsonError('');
                    } catch (err) {
                        setJsonError(err instanceof Error ? err.message : String(err));
                    }
                }} />
                {jsonError && <p role="alert" className="text-sm text-status-critical">{t('vx.json_invalid', { error: jsonError })}</p>}
            </div>
        );
    }

    return (
        <div className="space-y-5" data-testid="ccp-form">
            <section className="space-y-3">
                <div className="flex items-center justify-between">
                    <h3 className="text-sm font-semibold">{t('vx.ccp.what')}</h3>
                    <Button type="button" variant="ghost" size="sm" className="gap-1" onClick={() => { setJson(JSON.stringify(value, null, 2)); setJsonError(''); setAdvanced(true); }}>
                        <Braces size={16} /> {t('vx.advanced')}
                    </Button>
                </div>
                <div className="grid gap-3 md:grid-cols-2">
                    <div className="grid content-start gap-1"><Label htmlFor="ccp-name">{t('compliance.name')}</Label>
                        <Input id="ccp-name" value={value.name ?? ''} placeholder={t('vx.ccp.name_placeholder')} onChange={(e) => set({ name: e.target.value })} /></div>
                    <div className="grid content-start gap-1"><Label htmlFor="ccp-kind">{t('haccp.kind_label')}</Label>
                        <NativeSelect className="w-full" id="ccp-kind" value={value.kind} onChange={(e) => {
                            const kind = e.target.value as CCPKind;
                            const p = CCP_PRESETS[kind];
                            // A new point takes the usual limits of its kind; an existing one keeps its own.
                            onChange(value.id || !p ? { ...value, kind } : { ...value, kind, unit: p.unit, limit_min: p.min ?? null, limit_max: p.max ?? null });
                        }}>
                            {CCP_KINDS.map((k) => <option key={k} value={k}>{t(`haccp.kind.${k}`)}</option>)}
                        </NativeSelect></div>
                    <div className="grid content-start gap-1"><Label htmlFor="ccp-loc">{t('haccp.location')}</Label>
                        <Input id="ccp-loc" value={value.location ?? ''} placeholder={t('vx.ccp.location_placeholder')} onChange={(e) => set({ location: e.target.value })} /></div>
                    <div className="grid content-start gap-1"><Label htmlFor="ccp-hazard">{t('haccp.hazard')}</Label>
                        <Input id="ccp-hazard" value={value.hazard ?? ''} placeholder={t('vx.ccp.hazard_placeholder')} onChange={(e) => set({ hazard: e.target.value })} /></div>
                </div>
            </section>

            <section className="space-y-3 rounded-lg border p-3">
                <h3 className="text-sm font-semibold">{t('vx.ccp.limits')}</h3>
                <div className="grid gap-3 sm:grid-cols-3">
                    {(['limit_min', 'limit_max'] as const).map((k) => (
                        <div key={k} className="grid gap-1">
                            <Label htmlFor={`ccp-${k}`}>{t(`haccp.${k}`)}</Label>
                            <div className="relative">
                                <NumberInput id={`ccp-${k}`} className="pr-12" placeholder={t('vx.ccp.no_limit')}
                                    value={value[k] ?? null} invalid={invalidRange} onChange={(v) => set({ [k]: v })} />
                                {unit && <span className="pointer-events-none absolute right-3 top-1/2 -translate-y-1/2 text-xs text-muted-foreground">{unit}</span>}
                            </div>
                        </div>
                    ))}
                    <div className="grid content-start gap-1">
                        <Label htmlFor="ccp-unit">{t('haccp.unit')}</Label>
                        <Input id="ccp-unit" list="ccp-units" value={unit} onChange={(e) => set({ unit: e.target.value })} />
                        <datalist id="ccp-units">{CCP_UNITS.map((u) => <option key={u} value={u} />)}</datalist>
                    </div>
                </div>
                <p className={invalidRange || noLimit ? 'text-sm text-status-critical' : 'text-sm'} role={invalidRange || noLimit ? 'alert' : undefined}>
                    {invalidRange ? t('vx.ccp.range_invalid') : noLimit ? t('vx.ccp.need_limit') : t('vx.ccp.acceptable', { range: limitsSentence(value, t('vx.ccp.and')) })}
                </p>
                {preset && (
                    <p className="text-xs text-muted-foreground">
                        {t('vx.ccp.usual', { kind: t(`haccp.kind.${value.kind}`), range: limitsSentence({ limit_min: preset.min, limit_max: preset.max, unit: preset.unit }, t('vx.ccp.and')) })}
                        {' '}<button type="button" className="underline underline-offset-2" onClick={() => set({ unit: preset.unit, limit_min: preset.min ?? null, limit_max: preset.max ?? null })}>{t('vx.ccp.use_usual')}</button>
                    </p>
                )}
            </section>

            <section className="space-y-3">
                <h3 className="text-sm font-semibold">{t('vx.ccp.monitoring')}</h3>
                <div className="grid gap-3 md:grid-cols-3">
                    <div className="grid content-start gap-1 md:col-span-3"><Label htmlFor="ccp-tag">{t('vx.ccp.source')}</Label>
                        <TagSelect id="ccp-tag" value={value.tag_id ?? ''} onChange={(v) => set({ tag_id: v === '' ? null : v })} />
                        <p className="text-xs text-muted-foreground">{manual ? t('vx.ccp.manual_hint') : t('vx.ccp.tag_hint')}</p></div>
                    <div className="grid content-start gap-1"><Label htmlFor="ccp-int">{t('vx.ccp.interval')}</Label>
                        <div className="relative"><Input id="ccp-int" type="number" min={1} className="pr-12" value={value.interval_minutes ?? 60} onChange={(e) => set({ interval_minutes: Number(e.target.value) })} />
                            <span className="pointer-events-none absolute right-3 top-1/2 -translate-y-1/2 text-xs text-muted-foreground">min</span></div></div>
                    {!manual && (
                        <div className="grid content-start gap-1"><Label htmlFor="ccp-delay">{t('vx.ccp.delay')}</Label>
                            <div className="relative"><Input id="ccp-delay" type="number" min={0} className="pr-12"
                                value={Math.round((value.deviation_delay_s ?? 0) / 60)} onChange={(e) => set({ deviation_delay_s: Math.max(0, Number(e.target.value)) * 60 })} />
                                <span className="pointer-events-none absolute right-3 top-1/2 -translate-y-1/2 text-xs text-muted-foreground">min</span></div>
                            <p className="text-xs text-muted-foreground">{t('vx.ccp.delay_hint')}</p></div>
                    )}
                </div>
            </section>

            <section className="space-y-2">
                <Label htmlFor="ccp-plan">{t('haccp.plan')}</Label>
                <Textarea id="ccp-plan" rows={2} value={value.corrective_plan ?? ''} placeholder={t('vx.ccp.plan_placeholder')} onChange={(e) => set({ corrective_plan: e.target.value })} />
                <label className="flex items-center gap-2 text-sm"><Switch checked={!!value.enabled} onCheckedChange={(v) => set({ enabled: v })} /> {t('vx.ccp.enabled')}</label>
            </section>
        </div>
    );
}
