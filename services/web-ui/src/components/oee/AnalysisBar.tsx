import { useState, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import type { OEEProfile } from '@/api/dashboard';
import { Download } from '@/components/icons';
import { Button } from '@/components/ui/button';
import { Segmented, Toolbar } from '@/components/ui/filters';
import { NativeSelect } from '@/components/ui/native-select';
import { InfoTip } from '@/components/verticals/kit';
import { showApiError } from '@/lib/api-error-handler';
import { clocksDiffer, type OEEPeriodName } from '@/lib/oee';

/** What an analysis is about: a line or all of them, a period; and the file of what is on screen. */
export function AnalysisBar({ profiles, line, onLine, all = false, period, onPeriod, periods, help, onExport }: {
    profiles: OEEProfile[];
    line: number | null;
    onLine: (id: number | null) => void;
    /** All the lines together can be chosen. */
    all?: boolean;
    period: OEEPeriodName;
    onPeriod: (p: OEEPeriodName) => void;
    periods: OEEPeriodName[];
    /** Where the figures come from. */
    help: ReactNode;
    onExport: () => Promise<void>;
}) {
    const { t } = useTranslation();
    const [saving, setSaving] = useState(false);
    const save = async () => {
        setSaving(true);
        try {
            await onExport();
        } catch (e) {
            showApiError(e, t('oeeProfiles.export_failed'));
        } finally {
            setSaving(false);
        }
    };
    return (
        <Toolbar>
            <NativeSelect aria-label={t('oee.line')} value={line ?? ''} onChange={(e) => onLine(e.target.value ? Number(e.target.value) : null)} className="w-full sm:w-64">
                {all && <option value="">{t('oee.all_lines')}</option>}
                {profiles.map((p) => <option key={p.id} value={p.id}>{p.area_name ? `${p.name}, ${p.area_name}` : p.name}</option>)}
            </NativeSelect>
            <Segmented label={t('oee.period')} value={period} onValueChange={onPeriod} className="max-sm:w-full"
                options={periods.map((value) => ({ value, label: t(`oee.range_${value}`) }))} />
            <InfoTip label={t('oee.how_filled')}>{help}</InfoTip>
            <Button variant="outline" className="ml-auto" disabled={saving} onClick={() => void save()}>
                <Download size={16} /> {t('oeeProfiles.export_csv')}
            </Button>
        </Toolbar>
    );
}

/** The clock of the times on the page, when it is not the reader's. */
export function PlantClock({ tz, at, children }: { tz?: string; at?: string; children?: ReactNode }) {
    const { t } = useTranslation();
    const other = !!tz && !!at && clocksDiffer(tz, Date.parse(at));
    if (!other && !children) return null;
    return (
        <div className="space-y-1 text-xs text-muted-foreground">
            {children}
            {other && <p>{t('oee.plant_clock', { tz })}</p>}
        </div>
    );
}
