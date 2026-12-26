import { useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { RefreshCw } from '@/components/icons';
import { toast } from 'sonner';
import { Button } from '@/components/ui/button';
import { Field } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import { QueryState } from '@/components/ui/page-state';
import { Switch } from '@/components/ui/switch';
import { SettingsCard } from '@/components/settings/SettingsCard';
import { SaveBar, SettingsField } from '@/components/settings/SettingsForm';
import { energyApi, type EnergySettings } from '@/api/energy';
import { addDays } from '@/components/energy/period';
import { localDay } from '@/lib/automation';
import { apiError } from '@/lib/energyFormat';
import { useCalendars } from './shared';

export function GeneralTab({ admin }: { admin: boolean }) {
    const { data, isLoading, error, refetch } = useQuery({ queryKey: ['energy-settings'], queryFn: energyApi.settings });
    return (
        <QueryState isLoading={isLoading} error={error} onRetry={() => void refetch()} skeleton="form">
            {data && <GeneralForm admin={admin} initial={data} />}
        </QueryState>
    );
}

/** Works the days again from the history: after a new meter, or a tariff written late. */
function Backfill() {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [from, setFrom] = useState(() => addDays(localDay(), -30));
    const [to, setTo] = useState(() => localDay());
    const [busy, setBusy] = useState(false);
    const backwards = !!from && !!to && to < from;
    const run = async () => {
        setBusy(true);
        try {
            const r = await energyApi.backfill(from, to);
            toast.success(t('energy.settings.backfill_done', { days: r.days, rows: r.rows }));
            void qc.invalidateQueries();
        } catch (e) { toast.error(apiError(e)); } finally { setBusy(false); }
    };
    return (
        <SettingsCard title={t('energy.settings.backfill')} description={t('energy.settings.backfill_hint')}>
            <div className="flex flex-wrap items-end gap-3">
                <Field label={t('energy.from')} htmlFor="bf-from" className="max-sm:w-full"><Input id="bf-from" type="date" className="sm:w-40" value={from} onChange={(e) => setFrom(e.target.value)} /></Field>
                <Field label={t('energy.last_day')} htmlFor="bf-to" className="max-sm:w-full"><Input id="bf-to" type="date" className="sm:w-40" value={to} onChange={(e) => setTo(e.target.value)} /></Field>
                <Button variant="outline" className="max-sm:w-full" disabled={busy || !from || !to || backwards} onClick={() => void run()}>
                    <RefreshCw size={16} className={busy ? 'animate-spin' : ''} /> {t('energy.settings.backfill')}
                </Button>
            </div>
            {backwards && <p role="alert" className="text-xs font-medium text-status-critical">{t('energy.settings.need_order')}</p>}
        </SettingsCard>
    );
}

function GeneralForm({ admin, initial }: { admin: boolean; initial: EnergySettings }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const calendars = useCalendars();
    const [s, setS] = useState<EnergySettings>(initial);
    const [saving, setSaving] = useState(false);
    // Seed again when the saved settings change (after a save, another tab).
    const [seeded, setSeeded] = useState(initial);
    if (seeded !== initial) {
        setSeeded(initial);
        setS(initial);
    }
    const dirty = JSON.stringify(s) !== JSON.stringify(initial);
    const errors: Partial<Record<keyof EnergySettings, string>> = {};
    if (!(s.r2_min >= 0 && s.r2_min <= 1)) errors.r2_min = t('settingsUx.energy.err_r2');
    if (!(s.cv_rmse_max > 0)) errors.cv_rmse_max = t('settingsUx.energy.err_positive');
    if (!(s.peak_min_elapsed_s >= 0) || !Number.isInteger(s.peak_min_elapsed_s)) errors.peak_min_elapsed_s = t('settingsUx.energy.err_seconds');
    for (const k of ['hdd_base', 'cdd_base'] as const) if (!Number.isFinite(s[k])) errors[k] = t('settingsUx.energy.err_number');
    const valid = Object.keys(errors).length === 0;
    const save = async () => {
        if (!valid) return;
        setSaving(true);
        try {
            await energyApi.saveSettings(s);
            void qc.invalidateQueries({ queryKey: ['energy-settings'] });
            toast.success(t('settingsUx.energy.saved'));
        } catch (e) {
            toast.error(apiError(e));
        } finally {
            setSaving(false);
        }
    };
    const num = (k: 'hdd_base' | 'cdd_base' | 'r2_min' | 'cv_rmse_max' | 'peak_min_elapsed_s', label: string, help: string, unit?: string, step = 'any') => (
        <SettingsField id={`en-${k}`} label={label} help={help}>
            <div className="flex items-center gap-2">
                <Input id={`en-${k}`} type="number" step={step} disabled={!admin} className="w-28" aria-invalid={!!errors[k]}
                    value={Number.isFinite(s[k]) ? s[k] : ''}
                    onChange={(e) => setS({ ...s, [k]: e.target.value === '' ? NaN : Number(e.target.value) })} />
                {unit && <span className="text-sm text-muted-foreground">{unit}</span>}
            </div>
            {errors[k] && <p className="mt-1 text-xs font-medium text-status-critical" role="alert">{errors[k]}</p>}
        </SettingsField>
    );
    return (
        <div className="grid gap-6">
            <SettingsCard title={t('settingsUx.energy.general_title')} description={t('settingsUx.energy.general_desc')}
                footer={admin ? <SaveBar className="w-full" dirty={dirty} valid={valid} saving={saving}
                    onSave={() => void save()} onReset={() => setS(initial)} /> : undefined}>
                <div className="divide-y">
                    <SettingsField id="en-calendar" label={t('energy.settings.default_calendar')} help={t('settingsUx.energy.calendar_help')}>
                        <NativeSelect id="en-calendar" className="w-full max-w-sm" disabled={!admin} value={s.calendar} onChange={(e) => setS({ ...s, calendar: e.target.value })}>
                            {calendars.map((c) => <option key={c.value} value={c.value}>{c.label}</option>)}
                        </NativeSelect>
                    </SettingsField>
                    {num('hdd_base', t('energy.settings.hdd_base'), t('settingsUx.energy.hdd_help'), '°C')}
                    {num('cdd_base', t('energy.settings.cdd_base'), t('settingsUx.energy.cdd_help'), '°C')}
                    {num('r2_min', t('energy.settings.r2_min'), t('settingsUx.energy.r2_help'))}
                    {num('cv_rmse_max', t('energy.settings.cv_max'), t('settingsUx.energy.cv_help'))}
                    <SettingsField id="en-peak" label={t('energy.settings.peak_enabled')} help={t('settingsUx.energy.peak_help')}>
                        <Switch id="en-peak" disabled={!admin} checked={s.peak_enabled} onCheckedChange={(v) => setS({ ...s, peak_enabled: v })} />
                    </SettingsField>
                    {num('peak_min_elapsed_s', t('energy.settings.peak_min_elapsed'), t('settingsUx.energy.peak_elapsed_help'), 's', '1')}
                </div>
            </SettingsCard>
            {admin && <Backfill />}
        </div>
    );
}
