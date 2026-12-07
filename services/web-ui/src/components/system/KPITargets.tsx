import { useState } from 'react';
import { toast } from 'sonner';

import { systemApi, GlobalSettings } from '@/api/system';
import { Input } from '@/components/ui/input';
import { SettingsCard } from '@/components/settings/SettingsCard';
import { SaveBar, SettingsField } from '@/components/settings/SettingsForm';
import { showApiError } from '@/lib/api-error-handler';
import { useTranslation } from 'react-i18next';

// Definizione dichiarativa dei target — accoppia la chiave del setting
// alla label umana mostrata + alla direzione (≤ N o ≥ N). Aggiungere
// nuovi target = aggiungere una riga qui.
const TARGETS: { key: keyof GlobalSettings; label: string; direction: 'le' | 'ge'; unit?: string }[] = [
    { key: 'kpi_target_alarms_per_day' as keyof GlobalSettings,  label: 'kpiTargets.alarms_per_day', direction: 'le', unit: 'kpiTargets.per_day_unit' },
    { key: 'kpi_target_open_critical' as keyof GlobalSettings,   label: 'kpiTargets.open_critical', direction: 'le' },
    { key: 'kpi_target_bad_quality_1h' as keyof GlobalSettings,  label: 'kpiTargets.bad_quality', direction: 'le' },
    { key: 'kpi_target_writes_24h_min' as keyof GlobalSettings,  label: 'kpiTargets.writes_min', direction: 'ge' },
    { key: 'kpi_target_recipe_loads_24h_min' as keyof GlobalSettings, label: 'kpiTargets.recipes_min', direction: 'ge' },
    { key: 'kpi_target_logins_24h_min' as keyof GlobalSettings,  label: 'kpiTargets.logins_min', direction: 'ge' },
];

interface Props {
    initial?: GlobalSettings | null;
    onSaved?: () => void;
}

const valuesOf = (initial?: GlobalSettings | null): Record<string, string> => {
    const out: Record<string, string> = {};
    for (const t of TARGETS) {
        out[t.key as string] = (initial as unknown as Record<string, string | undefined> | null)?.[t.key as string] ?? '';
    }
    return out;
};

/** The targets of the dashboard's KPIs, saved together. Empty: no target, a neutral value. */
const KPITargets = ({ initial, onSaved }: Props) => {
    const { t: tr } = useTranslation();
    const [values, setValues] = useState<Record<string, string>>(() => valuesOf(initial));
    const [saving, setSaving] = useState(false);

    // Seed the form when initial settings arrive (or change after a save).
    const [seededFrom, setSeededFrom] = useState<{ v: Props['initial'] }>({ v: initial });
    if (seededFrom.v !== initial) {
        setSeededFrom({ v: initial });
        setValues(valuesOf(initial));
    }

    const saved = valuesOf(initial);
    const dirty = TARGETS.some((t) => (values[t.key as string] ?? '').trim() !== saved[t.key as string]);
    const errors: Record<string, string | undefined> = {};
    for (const t of TARGETS) {
        const v = (values[t.key as string] ?? '').trim();
        if (v !== '' && (!Number.isFinite(Number(v)) || Number(v) < 0)) errors[t.key as string] = tr('settingsUx.kpi.err_number');
    }
    const valid = Object.values(errors).every((e) => !e);

    const handleSave = async () => {
        if (!valid) return;
        setSaving(true);
        try {
            const payload: Record<string, string> = {};
            for (const t of TARGETS) payload[t.key as string] = (values[t.key as string] ?? '').trim();
            await systemApi.updateKPITargets(payload);
            toast.success(tr('kpiTargets.saved'));
            onSaved?.();
        } catch (e: unknown) {
            showApiError(e);
        } finally {
            setSaving(false);
        }
    };

    return (
        <SettingsCard title={tr('kpiTargets.title')} description={tr('kpiTargets.desc')}
            footer={<SaveBar className="w-full" dirty={dirty} valid={valid} saving={saving}
                onSave={() => void handleSave()} onReset={() => setValues(valuesOf(initial))} />}>
            <div className="divide-y">
                {TARGETS.map((t) => {
                    const id = t.key as string;
                    return (
                        <SettingsField key={id} id={id} label={tr(t.label)}
                            help={t.direction === 'le' ? tr('settingsUx.kpi.help_max') : tr('settingsUx.kpi.help_min')}>
                            <div className="flex items-center gap-2">
                                <span className="w-5 text-right font-mono text-sm text-muted-foreground" aria-hidden>
                                    {t.direction === 'le' ? '≤' : '≥'}
                                </span>
                                <Input id={id} type="number" min={0} step="0.1" className="max-w-[10rem]"
                                    value={values[id] ?? ''} aria-invalid={!!errors[id]}
                                    onChange={(e) => setValues((cur) => ({ ...cur, [id]: e.target.value }))}
                                    placeholder={tr('kpiTargets.ph')} />
                                {t.unit && <span className="text-sm text-muted-foreground">{tr(t.unit)}</span>}
                            </div>
                            {errors[id] && <p className="mt-1 text-xs text-destructive" role="alert">{errors[id]}</p>}
                        </SettingsField>
                    );
                })}
            </div>
        </SettingsCard>
    );
};

export default KPITargets;
