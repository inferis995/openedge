import type { ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { Download } from '@/components/icons';
import type { OEEProfile, OEESource } from '@/api/dashboard';
import { Button } from '@/components/ui/button';
import { Segmented, Toolbar } from '@/components/ui/filters';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { InfoTip } from '@/components/verticals/kit';
import type { StatusTone } from '@/lib/status';

/* eslint-disable react-refresh/only-export-components -- the small helpers live with the pieces that use them */

/** Under this an OEE without a target is worth a look: the same line as the dashboard. */
export const TYPICAL = 65;

export const oeeTone = (value: number, target?: number): StatusTone => (value >= (target || TYPICAL) ? 'neutral' : 'warning');

export const num = (v: number, lang: string, digits = 0) =>
    v.toLocaleString(lang, { minimumFractionDigits: digits, maximumFractionDigits: digits });

/** A percentage with its unit lighter than the figure. */
export const Pct = ({ value, digits = 0 }: { value: number; digits?: number }) => {
    const { i18n } = useTranslation();
    // One element: the cards a table becomes on a phone are flex rows, and would part the figure from its unit.
    return <span className="whitespace-nowrap">{num(value, i18n.language, digits)}<span className="ml-0.5 text-[0.85em] font-normal text-muted-foreground">%</span></span>;
};

/** One of the three factors. Not measured: the 100 behind it is neutral, not a reading. */
export const Factor = ({ value, source }: { value: number; source: OEESource }) => {
    const { t } = useTranslation();
    if (source === 'none') return <span className="text-muted-foreground" title={t('dashboardPage.source_none_hint')}>{t('dashboardPage.source_none')}</span>;
    return <Pct value={value} />;
};

/** Which profile the analysis is about. `overall`: the plant's own line can be picked too. */
export const ProfilePicker = ({ profiles, value, onChange, overall }: {
    profiles: OEEProfile[]; value: number | null; onChange: (id: number | null) => void; overall?: boolean;
}) => {
    const { t } = useTranslation();
    return (
        <Select value={value === null ? 'rollup' : String(value)} onValueChange={(v) => onChange(v === 'rollup' ? null : parseInt(v, 10))}>
            <SelectTrigger className="w-full sm:w-64" aria-label={t('oee.profile')}><SelectValue /></SelectTrigger>
            <SelectContent>
                {overall && <SelectItem value="rollup">{t('oeeProfiles.overall')}</SelectItem>}
                {profiles.map((p) => (
                    <SelectItem key={p.id} value={String(p.id)}>
                        {p.name}{p.area_name && <span className="text-muted-foreground">, {p.area_name}</span>}
                    </SelectItem>
                ))}
            </SelectContent>
        </Select>
    );
};

/** What stands above every analysis: which profile, which period, how it is made, the file. */
export function AnalysisBar<R extends string>({ picker, range, onRange, ranges, help, onExport }: {
    picker?: ReactNode;
    range: R;
    onRange: (r: R) => void;
    ranges: { value: R; label: string }[];
    help?: ReactNode;
    onExport?: () => void;
}) {
    const { t } = useTranslation();
    return (
        <Toolbar>
            {picker}
            <Segmented value={range} onValueChange={onRange} options={ranges} label={t('oee.period')} className="max-sm:w-full" />
            {help && <InfoTip label={t('oee.how_filled')}>{help}</InfoTip>}
            {onExport && (
                <Button variant="outline" className="ml-auto" onClick={onExport}>
                    <Download size={16} /> {t('oeeProfiles.export_csv')}
                </Button>
            )}
        </Toolbar>
    );
}
