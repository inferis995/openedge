import { useState, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { CCP_KINDS, type CCP, type CCPKind } from '@/api/compliance';
import { FieldGroup } from '@/components/mes/common';
import { TagField } from '@/components/resources/common';
import { Button } from '@/components/ui/button';
import { Field } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import { Switch } from '@/components/ui/switch';
import { Textarea } from '@/components/ui/textarea';
import { CCP_PRESETS, CCP_UNITS, numOrNull } from '@/lib/haccp';
import { cn } from '@/lib/utils';
import { fmtLimits, fmtReading } from './haccpText';

/** A number field that lets one type "-", "4," on the way to a number; empty is null. */
function NumberInput({ value, onChange, invalid, ...rest }: { value: number | null; onChange: (v: number | null) => void; invalid?: boolean; id: string; className?: string; placeholder?: string }) {
    const [text, setText] = useState(value == null ? '' : String(value));
    // Follow a value set from outside (a preset) unless it is what the text already says.
    if (numOrNull(text) !== value && !(text.trim() === '-' && value == null)) setText(value == null ? '' : String(value));
    return <Input {...rest} inputMode="decimal" aria-invalid={invalid} value={text} onChange={(e) => { setText(e.target.value); onChange(numOrNull(e.target.value)); }} />;
}

/** The control with its unit beside it. */
const WithUnit = ({ unit, children }: { unit: string; children: ReactNode }) => (
    <div className="flex items-center gap-2">{children}<span className="shrink-0 text-sm text-muted-foreground">{unit}</span></div>
);

/**
 * A critical control point as a form a quality manager fills without help:
 * what is controlled and where, the critical limits with their unit (and
 * the usual ones for the kind of point), how it is monitored, the planned
 * corrective action. The raw record stays under "Avanzate".
 */
export default function CcpForm({ value, onChange }: { value: Partial<CCP>; onChange: (c: Partial<CCP>) => void }) {
    const { t, i18n } = useTranslation();
    const [advanced, setAdvanced] = useState(false);
    const [json, setJson] = useState('');
    const [jsonError, setJsonError] = useState('');
    const set = (p: Partial<CCP>) => onChange({ ...value, ...p });
    const unit = value.unit ?? '';
    const preset = value.kind ? CCP_PRESETS[value.kind] : undefined;
    const manual = !value.tag_id;
    const invalidRange = value.limit_min != null && value.limit_max != null && value.limit_min > value.limit_max;
    const noLimit = value.limit_min == null && value.limit_max == null;
    const wrong = invalidRange || noLimit;
    const range = (c: { limit_min?: number | null; limit_max?: number | null; unit?: string }) => (c.limit_min != null && c.limit_max != null
        ? t('vx.ccp.between', { min: fmtReading(c.limit_min, i18n.language), max: fmtReading(c.limit_max, i18n.language), unit: c.unit ?? '' })
        : [fmtLimits(c, i18n.language, t), c.unit].filter(Boolean).join(' '));

    if (advanced) {
        return (
            <div className="space-y-2">
                <div className="flex items-start justify-between gap-4">
                    <p className="text-sm text-muted-foreground">{t('vx.advanced_hint')}</p>
                    <Button type="button" variant="outline" size="sm" className="shrink-0" disabled={!!jsonError} onClick={() => setAdvanced(false)}>{t('vx.show_form')}</Button>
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
            <FieldGroup title={t('vx.ccp.what')}>
                <Field label={t('compliance.name')} htmlFor="ccp-name"><Input id="ccp-name" value={value.name ?? ''} placeholder={t('vx.ccp.name_placeholder')} onChange={(e) => set({ name: e.target.value })} /></Field>
                <Field label={t('haccp.kind_label')} htmlFor="ccp-kind">
                    <NativeSelect className="w-full" id="ccp-kind" value={value.kind} onChange={(e) => {
                        const kind = e.target.value as CCPKind;
                        const p = CCP_PRESETS[kind];
                        // A new point takes the usual limits of its kind; an existing one keeps its own.
                        onChange(value.id || !p ? { ...value, kind } : { ...value, kind, unit: p.unit, limit_min: p.min ?? null, limit_max: p.max ?? null });
                    }}>
                        {CCP_KINDS.map((k) => <option key={k} value={k}>{t(`haccp.kind.${k}`)}</option>)}
                    </NativeSelect>
                </Field>
                <Field label={t('haccp.location')} htmlFor="ccp-loc" optional><Input id="ccp-loc" value={value.location ?? ''} placeholder={t('vx.ccp.location_placeholder')} onChange={(e) => set({ location: e.target.value })} /></Field>
                <Field label={t('haccp.hazard')} htmlFor="ccp-hazard" optional><Input id="ccp-hazard" value={value.hazard ?? ''} placeholder={t('vx.ccp.hazard_placeholder')} onChange={(e) => set({ hazard: e.target.value })} /></Field>
            </FieldGroup>

            <FieldGroup title={t('vx.ccp.limits')} className="grid-cols-2 sm:grid-cols-[1fr_1fr_7rem]">
                {(['limit_min', 'limit_max'] as const).map((k) => (
                    <Field key={k} label={t(`haccp.${k}`)} htmlFor={`ccp-${k}`}>
                        <WithUnit unit={unit}><NumberInput id={`ccp-${k}`} placeholder={t('vx.ccp.no_limit')} value={value[k] ?? null} invalid={invalidRange} onChange={(v) => set({ [k]: v })} /></WithUnit>
                    </Field>
                ))}
                <Field label={t('haccp.unit')} htmlFor="ccp-unit">
                    <Input id="ccp-unit" list="ccp-units" value={unit} onChange={(e) => set({ unit: e.target.value })} />
                    <datalist id="ccp-units">{CCP_UNITS.map((u) => <option key={u} value={u} />)}</datalist>
                </Field>
                <div className="col-span-full space-y-1 text-sm">
                    <p className={cn('font-medium', wrong && 'text-status-critical')} role={wrong ? 'alert' : undefined}>
                        {invalidRange ? t('vx.ccp.range_invalid') : noLimit ? t('vx.ccp.need_limit') : t('vx.ccp.acceptable', { range: range(value) })}
                    </p>
                    {preset && (
                        <p className="text-muted-foreground">
                            {t('vx.ccp.usual', { kind: t(`haccp.kind.${value.kind}`).toLowerCase(), range: range({ limit_min: preset.min, limit_max: preset.max, unit: preset.unit }) })}
                            {' '}<button type="button" className="font-medium text-primary hover:underline" onClick={() => set({ unit: preset.unit, limit_min: preset.min ?? null, limit_max: preset.max ?? null })}>{t('vx.ccp.use_usual')}</button>
                        </p>
                    )}
                </div>
            </FieldGroup>

            <FieldGroup title={t('vx.ccp.monitoring')}>
                <TagField className="col-span-full" label={t('vx.ccp.source')} value={value.tag_id ?? null} onChange={(v) => set({ tag_id: v })} hint={manual ? t('vx.ccp.manual_hint') : t('vx.ccp.tag_hint')} />
                <Field label={t('vx.ccp.interval')} htmlFor="ccp-int">
                    <WithUnit unit="min"><Input id="ccp-int" type="number" min={1} className="w-28" value={value.interval_minutes ?? 60} onChange={(e) => set({ interval_minutes: Number(e.target.value) })} /></WithUnit>
                </Field>
                {!manual && (
                    <Field label={t('vx.ccp.delay')} htmlFor="ccp-delay" hint={t('vx.ccp.delay_hint')}>
                        <WithUnit unit="min"><Input id="ccp-delay" type="number" min={0} className="w-28" value={Math.round((value.deviation_delay_s ?? 0) / 60)}
                            onChange={(e) => set({ deviation_delay_s: Math.max(0, Number(e.target.value)) * 60 })} /></WithUnit>
                    </Field>
                )}
            </FieldGroup>

            <FieldGroup title={t('vx.ccp.response')} className="sm:grid-cols-1">
                <Field label={t('haccp.plan')} htmlFor="ccp-plan" optional><Textarea id="ccp-plan" rows={2} value={value.corrective_plan ?? ''} placeholder={t('vx.ccp.plan_placeholder')} onChange={(e) => set({ corrective_plan: e.target.value })} /></Field>
            </FieldGroup>

            <div className="flex flex-wrap items-center justify-between gap-3 border-t pt-4">
                <label className="flex items-center gap-2 text-sm"><Switch checked={!!value.enabled} onCheckedChange={(v) => set({ enabled: v })} /> {t('vx.ccp.enabled')}</label>
                <Button type="button" variant="ghost" size="sm" onClick={() => { setJson(JSON.stringify(value, null, 2)); setJsonError(''); setAdvanced(true); }}>{t('vx.advanced')}</Button>
            </div>
        </div>
    );
}
