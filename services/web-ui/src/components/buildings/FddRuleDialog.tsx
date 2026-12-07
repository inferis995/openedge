import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Braces, RotateCcw } from 'lucide-react';
import type { FddRule, FddRuleInstance } from '@/api/buildings';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Switch } from '@/components/ui/switch';
import { Textarea } from '@/components/ui/textarea';
import { effectiveParams, paramOverrides, persistenceParts } from '@/lib/fddParams';

const selectClass = 'h-9 w-full rounded-md border border-input bg-background px-2 text-sm';

export interface FddRuleSettings { enabled: boolean; severity: string; for_s: number; params: Record<string, number> }

/**
 * One FDD rule on one unit, as a form: on/off, how serious, how long the
 * condition must last, and each threshold with its unit and the library's
 * default beside it. The parameters' JSON stays under "Avanzate".
 */
export default function FddRuleDialog({ rule, def, canEdit, saving, onSave, onClose }: {
    rule: FddRuleInstance;
    def?: FddRule;
    canEdit: boolean;
    saving?: boolean;
    onSave: (s: FddRuleSettings) => void;
    onClose: () => void;
}) {
    const { t, i18n } = useTranslation();
    const en = i18n.language.startsWith('en');
    const defs = def?.params ?? [];
    const [enabled, setEnabled] = useState(rule.enabled);
    const [severity, setSeverity] = useState(rule.severity || def?.severity || 'warning');
    const p0 = persistenceParts(rule.for_s);
    const [forValue, setForValue] = useState(String(p0.value));
    const [forUnit, setForUnit] = useState<'s' | 'min'>(p0.unit);
    const [values, setValues] = useState<Record<string, string>>(() =>
        Object.fromEntries(Object.entries(effectiveParams(defs, rule.params)).map(([k, v]) => [k, String(v)])));
    const [advanced, setAdvanced] = useState(false);
    const [json, setJson] = useState('');
    const [jsonError, setJsonError] = useState('');
    const fmt = (v: number) => v.toLocaleString(i18n.language);
    const forS = Math.max(0, Math.round((Number(forValue.replace(',', '.')) || 0) * (forUnit === 'min' ? 60 : 1)));

    const save = () => {
        let params = paramOverrides(defs, values);
        if (advanced) {
            try {
                params = JSON.parse(json || '{}') as Record<string, number>;
            } catch (e) {
                setJsonError(e instanceof Error ? e.message : String(e));
                return;
            }
        }
        onSave({ enabled, severity, for_s: forS, params });
    };

    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-h-[90vh] max-w-xl overflow-y-auto">
                <DialogHeader>
                    <DialogTitle>{en ? rule.name_en : rule.name_it}</DialogTitle>
                    {def && <DialogDescription>{en ? def.description_en : def.description_it}</DialogDescription>}
                </DialogHeader>
                <fieldset disabled={!canEdit} className="grid gap-4">
                    <label className="flex items-center gap-3 text-sm"><Switch checked={enabled} onCheckedChange={setEnabled} /> {t('vx.fdd.rule_enabled')}</label>
                    <div className="grid gap-3 sm:grid-cols-2">
                        <div className="grid content-start gap-1">
                            <Label htmlFor="fdd-sev">{t('bld.fdd.severity')}</Label>
                            <select id="fdd-sev" className={selectClass} value={severity} onChange={(e) => setSeverity(e.target.value)}>
                                {['info', 'warning', 'critical'].map((s) => <option key={s} value={s}>{t(`bld.severity.${s}`, { defaultValue: s })}</option>)}
                            </select>
                        </div>
                        <div className="grid content-start gap-1">
                            <Label htmlFor="fdd-for">{t('vx.fdd.persistence')}</Label>
                            <div className="grid grid-cols-[1fr_6rem] gap-2">
                                <Input id="fdd-for" inputMode="decimal" value={forValue} onChange={(e) => setForValue(e.target.value)} />
                                <select className={selectClass} value={forUnit} aria-label={t('vx.fdd.time_unit')} onChange={(e) => setForUnit(e.target.value as 's' | 'min')}>
                                    <option value="s">{t('vx.fdd.seconds')}</option>
                                    <option value="min">{t('vx.fdd.minutes')}</option>
                                </select>
                            </div>
                            <p className="text-xs text-muted-foreground">{t('vx.fdd.persistence_hint', { def: def ? persistenceParts(def.for_s).value : '—', unit: def ? t(persistenceParts(def.for_s).unit === 'min' ? 'vx.fdd.minutes' : 'vx.fdd.seconds') : '' })}</p>
                        </div>
                    </div>

                    <div className="space-y-2">
                        <div className="flex items-center justify-between">
                            <h3 className="text-sm font-semibold">{t('vx.fdd.thresholds')}</h3>
                            {defs.length > 0 && (
                                <Button type="button" variant="ghost" size="sm" className="gap-1" onClick={() => {
                                    if (!advanced) setJson(JSON.stringify(paramOverrides(defs, values), null, 2));
                                    setJsonError('');
                                    setAdvanced(!advanced);
                                }}><Braces size={14} /> {advanced ? t('vx.show_form') : t('vx.advanced')}</Button>
                            )}
                        </div>
                        {defs.length === 0 && <p className="text-sm text-muted-foreground">{t('vx.fdd.no_params')}</p>}
                        {advanced ? (
                            <div className="space-y-1">
                                <p className="text-xs text-muted-foreground">{t('vx.fdd.json_hint')}</p>
                                <Textarea rows={6} className="font-mono text-xs" aria-label="JSON" value={json} onChange={(e) => { setJson(e.target.value); setJsonError(''); }} />
                                {jsonError && <p className="text-sm text-status-critical" role="alert">{t('vx.json_invalid', { error: jsonError })}</p>}
                            </div>
                        ) : defs.map((d) => {
                            const changed = values[d.key] !== '' && Number(values[d.key]) !== d.default;
                            return (
                                <div key={d.key} className="grid gap-1">
                                    <Label htmlFor={`fdd-p-${d.key}`}>{en ? d.en : d.it}</Label>
                                    <div className="flex items-center gap-2">
                                        <div className="relative max-w-48 flex-1">
                                            <Input id={`fdd-p-${d.key}`} inputMode="decimal" className="pr-14" value={values[d.key] ?? ''}
                                                onChange={(e) => setValues({ ...values, [d.key]: e.target.value })} />
                                            {d.unit && <span className="pointer-events-none absolute right-3 top-1/2 -translate-y-1/2 text-xs text-muted-foreground">{d.unit}</span>}
                                        </div>
                                        <span className="text-xs text-muted-foreground">{t('vx.fdd.default', { value: fmt(d.default), unit: d.unit })}</span>
                                        {changed && canEdit && (
                                            <Button type="button" variant="ghost" size="icon" className="size-8" aria-label={t('vx.fdd.reset', { name: en ? d.en : d.it })}
                                                onClick={() => setValues({ ...values, [d.key]: String(d.default) })}><RotateCcw size={14} /></Button>
                                        )}
                                    </div>
                                </div>
                            );
                        })}
                    </div>
                    {def && (
                        <div className="rounded-md bg-muted/50 p-3 text-sm">
                            <div className="font-medium">{t('bld.fdd.action')}</div>
                            <p className="text-muted-foreground">{en ? def.action_en : def.action_it}</p>
                        </div>
                    )}
                </fieldset>
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{canEdit ? t('common.cancel') : t('common.close')}</Button>
                    {canEdit && <Button onClick={save} disabled={saving}>{t('common.save')}</Button>}
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}
