import { useState, useCallback } from 'react';
import { useQuery } from '@tanstack/react-query';
import {
    Shield,
    CheckCircle2,
    XCircle,
    ChevronDown,
    ChevronRight,
    RefreshCw,
    Filter,
} from '@/components/icons';
import { Button } from '@/components/ui/button';
import { Badge } from '@/components/ui/badge';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { auditApi, AuditLog, AuditFilters } from '@/api/audit';
import { useTranslation } from 'react-i18next';
import i18n from '@/i18n';
import { SettingsPageHeader } from '@/components/settings/SettingsPageHeader';

const PRESET_RANGES = [
    { label: 'auditPage.range_1', hours: 1 },
    { label: 'auditPage.range_6', hours: 6 },
    { label: 'auditPage.range_24', hours: 24 },
    { label: 'auditPage.range_168', hours: 168 },
    { label: 'auditPage.range_720', hours: 720 },
] as const;

const ACTION_COLORS: Record<string, string> = {
    'tag.write': 'bg-status-info/10 text-status-info',
    'auth.login': 'bg-status-good/10 text-status-good',
    'auth.logout': 'bg-muted text-muted-foreground',
    'recipe.load': 'bg-status-info/10 text-status-info',
    'user.create': 'bg-status-warning/10 text-status-warning',
    'user.delete': 'bg-status-critical/10 text-status-critical',
    'org.create': 'bg-status-info/10 text-status-info',
    'org.delete': 'bg-status-critical/10 text-status-critical',
};

const actionColor = (action: string) =>
    ACTION_COLORS[action] ?? 'bg-muted text-muted-foreground';

function formatTs(iso: string): string {
    const d = new Date(iso);
    return d.toLocaleString(i18n.language, {
        month: 'short', day: '2-digit',
        hour: '2-digit', minute: '2-digit', second: '2-digit',
    });
}

function DetailsCell({ details }: { details: Record<string, unknown> | null }) {
    const { t } = useTranslation();
    const [open, setOpen] = useState(false);
    if (!details || Object.keys(details).length === 0) return <span className="text-muted-foreground text-xs">—</span>;
    return (
        <div>
            <button
                onClick={() => setOpen(v => !v)}
                className="flex items-center gap-1 text-xs text-muted-foreground hover:text-foreground transition-colors"
            >
                {open ? <ChevronDown className="h-3 w-3" /> : <ChevronRight className="h-3 w-3" />}
                {open ? t('auditPage.hide') : t('auditPage.show')}
            </button>
            {open && (
                <pre className="mt-2 rounded bg-muted px-3 py-2 text-xs leading-relaxed font-mono overflow-auto max-h-40 max-w-sm">
                    {JSON.stringify(details, null, 2)}
                </pre>
            )}
        </div>
    );
}

export default function AuditPage() {
    const { t } = useTranslation();
    const [rangeHours, setRangeHours] = useState(24);
    const [actionFilter, setActionFilter] = useState('');
    const [successFilter, setSuccessFilter] = useState<'' | 'true' | 'false'>('');

    const buildFilters = useCallback((): AuditFilters => {
        const start = new Date(Date.now() - rangeHours * 3600 * 1000).toISOString();
        const f: AuditFilters = { start, limit: 500 };
        if (actionFilter) f.action = actionFilter;
        if (successFilter !== '') f.success = successFilter;
        return f;
    }, [rangeHours, actionFilter, successFilter]);

    const { data: logs = [], isFetching, refetch } = useQuery<AuditLog[]>({
        queryKey: ['audit-logs', rangeHours, actionFilter, successFilter],
        queryFn: () => auditApi.getLogs(buildFilters()),
        refetchInterval: 30_000,
    });

    const { data: actions = [] } = useQuery<string[]>({
        queryKey: ['audit-actions'],
        queryFn: () => auditApi.getActions(),
        staleTime: 5 * 60_000,
    });

    const successCount = logs.filter(l => l.success).length;
    const failCount = logs.length - successCount;

    return (
        <div className="space-y-6">
            {/* Header */}
            <SettingsPageHeader
                icon={Shield}
                title={t('auditPage.title')}
                description={t('auditPage.subtitle')}
                actions={<>
                <Button variant="outline" size="sm" onClick={() => refetch()} disabled={isFetching}>
                    <RefreshCw className={`size-4 mr-2 ${isFetching ? 'animate-spin' : ''}`} />
                    {t('auditPage.refresh')}
                </Button>
                </>}
            />

            {/* Summary cards */}
            <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 gap-4">
                <div className="rounded-lg border bg-card p-4">
                    <p className="text-sm text-muted-foreground">{t('auditPage.total')}</p>
                    <p className="text-3xl font-semibold mt-1">{logs.length}</p>
                </div>
                <div className="rounded-lg border bg-card p-4">
                    <p className="text-sm text-muted-foreground flex items-center gap-1.5">
                        <CheckCircle2 className="size-4 text-status-good" /> {t('auditPage.successful')}
                    </p>
                    <p className="text-3xl font-semibold mt-1 text-status-good">{successCount}</p>
                </div>
                <div className="rounded-lg border bg-card p-4">
                    <p className="text-sm text-muted-foreground flex items-center gap-1.5">
                        <XCircle className="size-4 text-status-critical" /> {t('auditPage.failed')}
                    </p>
                    <p className="text-3xl font-semibold mt-1 text-status-critical">{failCount}</p>
                </div>
            </div>

            {/* Filters */}
            <div className="flex flex-wrap items-center gap-3 rounded-lg border bg-card p-4">
                <Filter className="size-4 text-muted-foreground" />
                <Select value={String(rangeHours)} onValueChange={v => setRangeHours(Number(v))}>
                    <SelectTrigger className="w-36">
                        <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                        {PRESET_RANGES.map(r => (
                            <SelectItem key={r.hours} value={String(r.hours)}>{t(r.label)}</SelectItem>
                        ))}
                    </SelectContent>
                </Select>

                <Select value={actionFilter || 'all'} onValueChange={v => setActionFilter(v === 'all' ? '' : v)}>
                    <SelectTrigger className="w-44">
                        <SelectValue placeholder={t('auditPage.all_actions')} />
                    </SelectTrigger>
                    <SelectContent>
                        <SelectItem value="all">{t('auditPage.all_actions')}</SelectItem>
                        {actions.map(a => (
                            <SelectItem key={a} value={a}>{a}</SelectItem>
                        ))}
                    </SelectContent>
                </Select>

                <Select value={successFilter || 'all'} onValueChange={v => setSuccessFilter(v === 'all' ? '' : v as 'true' | 'false')}>
                    <SelectTrigger className="w-36">
                        <SelectValue placeholder={t('auditPage.all_results')} />
                    </SelectTrigger>
                    <SelectContent>
                        <SelectItem value="all">{t('auditPage.all_results')}</SelectItem>
                        <SelectItem value="true">{t('auditPage.success_only')}</SelectItem>
                        <SelectItem value="false">{t('auditPage.failures_only')}</SelectItem>
                    </SelectContent>
                </Select>

                <span className="ml-auto text-xs text-muted-foreground">
                    {t('auditPage.count', { count: logs.length })}
                </span>
            </div>

            {/* Table */}
            <div className="rounded-lg border bg-card overflow-hidden">
                <div className="overflow-x-auto">
                    <table className="w-full text-sm">
                        <thead>
                            <tr className="border-b bg-muted/40">
                                <th className="text-left px-4 py-3 font-medium text-muted-foreground w-44">{t('auditPage.col_time')}</th>
                                <th className="text-left px-4 py-3 font-medium text-muted-foreground w-32">{t('auditPage.col_user')}</th>
                                <th className="text-left px-4 py-3 font-medium text-muted-foreground w-44">{t('auditPage.col_action')}</th>
                                <th className="text-left px-4 py-3 font-medium text-muted-foreground w-20">{t('auditPage.col_result')}</th>
                                <th className="text-left px-4 py-3 font-medium text-muted-foreground w-32">{t('auditPage.col_ip')}</th>
                                <th className="text-left px-4 py-3 font-medium text-muted-foreground">{t('auditPage.col_details')}</th>
                            </tr>
                        </thead>
                        <tbody className="divide-y">
                            {logs.length === 0 && (
                                <tr>
                                    <td colSpan={6} className="px-4 py-12 text-center text-muted-foreground">
                                        {isFetching ? t('common.loading') : t('auditPage.empty')}
                                    </td>
                                </tr>
                            )}
                            {logs.map(log => (
                                <tr key={log.id} className="hover:bg-muted/30 transition-colors">
                                    <td className="px-4 py-3 font-mono text-xs text-muted-foreground whitespace-nowrap">
                                        {formatTs(log.created_at)}
                                    </td>
                                    <td className="px-4 py-3 font-medium truncate max-w-[120px]" title={log.username}>
                                        {log.username || <span className="text-muted-foreground italic">{t('auditPage.system')}</span>}
                                    </td>
                                    <td className="px-4 py-3">
                                        <span className={`inline-flex items-center rounded-md px-2 py-0.5 text-xs font-medium ${actionColor(log.action)}`}>
                                            {log.action}
                                        </span>
                                    </td>
                                    <td className="px-4 py-3">
                                        {log.success
                                            ? <Badge variant="outline" className="border-status-good/30 text-status-good">{t('auditPage.ok')}</Badge>
                                            : <Badge variant="outline" className="border-status-critical/30 text-status-critical">{t('auditPage.fail')}</Badge>
                                        }
                                    </td>
                                    <td className="px-4 py-3 font-mono text-xs text-muted-foreground">
                                        {log.ip_address || '—'}
                                    </td>
                                    <td className="px-4 py-3">
                                        <DetailsCell details={log.details} />
                                    </td>
                                </tr>
                            ))}
                        </tbody>
                    </table>
                </div>
            </div>
        </div>
    );
}
