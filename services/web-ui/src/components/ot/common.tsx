// Pieces the OT inventory pages share (docs/modules/OT_ASSETS.md): the
// sources, exposure and severity in words, the inventory zones an assessment
// can take its zones from, the report download.
import { Fragment, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Download } from '@/components/icons';
import { otApi, type Zone } from '@/api/otAssets';
import { Button } from '@/components/ui/button';
import { RangeBar } from '@/components/ui/range-bar';
import { StatusBadge } from '@/components/ui/status-badge';
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from '@/components/ui/dropdown-menu';
import { showApiError } from '@/lib/api-error-handler';
import { PriorityLabel } from '@/components/ui/priority-mark';
import { confidenceTone, download, exposureTone } from '@/lib/otAssets';
import { severityPriority } from '@/lib/status';
import { cn } from '@/lib/utils';

/** Where the values of an asset came from, each explained on hover. */
export function SourceBadges({ sources, className }: { sources: string[]; className?: string }) {
    const { t } = useTranslation();
    return (
        <span className={cn('text-sm', className)}>
            {sources.map((s, i) => (
                <Fragment key={s}>
                    {i > 0 && ', '}
                    <span title={t(`ota.source_help.${s}`, { defaultValue: '' })}>{t(`ota.source.${s}`, { defaultValue: s })}</span>
                </Fragment>
            ))}
        </span>
    );
}

/** The exposure (0 to 100) on its scale. `plain` where a severity beside it already carries the colour. */
export function ExposureBadge({ value, plain }: { value: number; plain?: boolean }) {
    const { t, i18n } = useTranslation();
    if (!value) return <span className="text-muted-foreground">–</span>;
    const tone = exposureTone(value);
    return (
        <span className="inline-flex items-center gap-2" title={t('ota.exposure_help')}>
            <span className="min-w-[3ch] shrink-0 whitespace-nowrap text-right">{new Intl.NumberFormat(i18n.language, { maximumFractionDigits: 0 }).format(value)}</span>
            <RangeBar value={value} tone={plain || tone === 'info' ? 'neutral' : tone} className="h-1.5 w-14 shrink-0" />
        </span>
    );
}

export function SeverityBadge({ severity, score }: { severity: string; score: number | null }) {
    const { t, i18n } = useTranslation();
    return (
        <PriorityLabel level={severityPriority(severity)}>
            {t(`ota.severity.${severity}`)}{score != null ? ` ${new Intl.NumberFormat(i18n.language, { minimumFractionDigits: 1, maximumFractionDigits: 1 }).format(score)}` : ''}
        </PriorityLabel>
    );
}

/** How sure a match is: in colour only when it is weak and a person should look twice. */
export function ConfidenceBadge({ value }: { value: number }) {
    const { t } = useTranslation();
    const text = <span title={t('ota.vuln.confidence_help')}>{value} %</span>;
    return confidenceTone(value) === 'warning' ? <StatusBadge tone="warning">{text}</StatusBadge> : text;
}

export function KevBadge() {
    const { t } = useTranslation();
    return <StatusBadge tone="critical"><span title={t('ota.kev_help')}>KEV</span></StatusBadge>;
}

/** The report of the inventory, vulnerabilities by zone, zones and conduits. `extra`: what else the page downloads. */
export function ReportButton({ org, extra = [] }: { org: number; extra?: { label: string; onSelect: () => void }[] }) {
    const { t, i18n } = useTranslation();
    const [busy, setBusy] = useState(false);
    const get = async (format: 'pdf' | 'xlsx', lang: string) => {
        setBusy(true);
        try {
            download(await otApi.report(org, lang, format), `ot-assets-${lang}.${format}`);
        } catch (e) {
            showApiError(e, t('ota.report_failed'));
        } finally {
            setBusy(false);
        }
    };
    const lang = i18n.language.startsWith('en') ? 'en' : 'it';
    return (
        <DropdownMenu>
            <DropdownMenuTrigger asChild>
                <Button variant="outline" disabled={busy}><Download className="size-4" aria-hidden />{t('ota.report')}</Button>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end">
                <DropdownMenuItem onSelect={() => void get('pdf', lang)}>{t('ota.report_pdf')}</DropdownMenuItem>
                <DropdownMenuItem onSelect={() => void get('pdf', lang === 'it' ? 'en' : 'it')}>{t('ota.report_pdf_other')}</DropdownMenuItem>
                <DropdownMenuItem onSelect={() => void get('xlsx', lang)}>{t('ota.report_xlsx')}</DropdownMenuItem>
                {extra.length > 0 && <DropdownMenuSeparator />}
                {extra.map((x) => <DropdownMenuItem key={x.label} onSelect={x.onSelect}>{x.label}</DropdownMenuItem>)}
            </DropdownMenuContent>
        </DropdownMenu>
    );
}

/**
 * The inventory's zones an assessment's zones can be taken from (name,
 * SL-T and a reference to the zone): nothing is drawn when the
 * organization has no inventory zones or the module is off.
 */
export function InventoryZonePicker({ org, onPick, taken }: {
    org: number;
    onPick: (z: { name: string; sl_target: number; description: string; zone_ref: number }) => void;
    taken: number[];
}) {
    const { t } = useTranslation();
    const zones = useQuery({ queryKey: ['ota-zones-pick', org], queryFn: () => otApi.zones(org), retry: false, staleTime: 60_000 });
    const free = (zones.data ?? []).filter((z: Zone) => !taken.includes(z.id));
    if (zones.isError || !zones.data || zones.data.length === 0) return null;
    return (
        <div className="flex flex-wrap items-center gap-2 border-y py-2 text-sm">
            <span className="text-muted-foreground">{t('ota.pick_zones')}</span>
            {free.map((z) => (
                <Button key={z.id} type="button" size="sm" variant="outline"
                    onClick={() => onPick({ name: z.name, sl_target: z.sl_target, description: z.description, zone_ref: z.id })}>
                    {z.name} (SL {z.sl_target})
                </Button>
            ))}
            {free.length === 0 && <span className="text-muted-foreground">{t('ota.pick_zones_all')}</span>}
        </div>
    );
}
