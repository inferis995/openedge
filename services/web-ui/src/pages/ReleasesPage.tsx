import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';

import { updatesApi, type EdgeRelease, type FleetUpdateRow } from '@/api/updates';
import { Download, PackageOpen, Plus, RefreshCw } from '@/components/icons';
import { SettingsPageHeader } from '@/components/settings/SettingsPageHeader';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { Field } from '@/components/ui/field';
import { IconButton } from '@/components/ui/icon-button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Switch } from '@/components/ui/switch';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Textarea } from '@/components/ui/textarea';
import { Section } from '@/components/verticals/kit';
import { when } from '@/lib/backup';
import { toCsv } from '@/lib/csv';
import { startLoad } from '@/lib/startLoad';
import type { StatusTone } from '@/lib/status';

const TONES: Record<string, StatusTone> = {
    pending: 'neutral', approved: 'info', updating: 'info', success: 'good', failed: 'critical', rolled_back: 'warning',
};

const SHA256_RE = /^[0-9a-fA-F]{64}$/;
const EMPTY = { version: '', release_notes: '', artifact_url: '', sha256_checksum: '', is_stable: true };

const Missing = () => <span className="text-muted-foreground">–</span>;

const ReleasesPage = () => {
    const { t } = useTranslation();
    const [releases, setReleases] = useState<EdgeRelease[] | null>(null);
    const [fleet, setFleet] = useState<FleetUpdateRow[]>([]);
    const [error, setError] = useState<unknown>(null);
    const [loading, setLoading] = useState(true);
    const [dialogOpen, setDialogOpen] = useState(false);
    const [publishing, setPublishing] = useState(false);
    const [form, setForm] = useState(EMPTY);
    const [formErrors, setFormErrors] = useState<Partial<Record<keyof typeof EMPTY, string>>>({});

    // Fetch without flipping the loading flag first: on mount it is already true.
    const fetchData = async () => {
        try {
            const [r, f] = await Promise.all([
                updatesApi.listReleases(),
                updatesApi.getFleetStatus(),
            ]);
            setReleases(r);
            setFleet(f);
            setError(null);
        } catch (err) {
            console.error('Failed to load release data', err);
            setError(err);
        } finally {
            setLoading(false);
        }
    };

    const loadData = () => {
        setLoading(true);
        return fetchData();
    };

    useEffect(() => { startLoad(fetchData); }, []);

    const change = (key: keyof typeof EMPTY, value: string | boolean) => {
        setForm((f) => ({ ...f, [key]: value }));
        setFormErrors((e) => ({ ...e, [key]: undefined }));
    };
    const openDialog = (open: boolean) => {
        setDialogOpen(open);
        setFormErrors({});
    };

    const validate = () => {
        const errs: typeof formErrors = {};
        if (!form.version.trim()) errs.version = t('releasesPage.err_version');
        if (!form.artifact_url.trim()) errs.artifact_url = t('releasesPage.err_url');
        if (!SHA256_RE.test(form.sha256_checksum)) errs.sha256_checksum = t('releasesPage.err_sha');
        return errs;
    };

    const handlePublish = async () => {
        const errs = validate();
        setFormErrors(errs);
        if (Object.keys(errs).length > 0) return;
        setPublishing(true);
        try {
            await updatesApi.createRelease(form);
            toast.success(t('releasesPage.published_ok', { version: form.version }));
            openDialog(false);
            setForm(EMPTY);
            await loadData();
        } catch (err) {
            toast.error(t('releasesPage.publish_failed'));
            console.error(err);
        } finally {
            setPublishing(false);
        }
    };

    const exportCSV = () => {
        const headers = ['org_id', 'org_name', 'version', 'status', 'approved_at', 'completed_at', 'error_msg'];
        const rows = fleet.map((r) => [
            r.org_id, r.org_name, r.version, r.status,
            r.approved_at || '', r.completed_at || '', r.error_msg || '',
        ]);
        const url = URL.createObjectURL(new Blob([toCsv([headers, ...rows])], { type: 'text/csv' }));
        const a = document.createElement('a');
        a.href = url;
        a.download = `fleet-update-status-${new Date().toLocaleDateString('sv-SE')}.csv`;
        a.click();
        URL.revokeObjectURL(url);
    };

    const publishButton = (
        <Button size="sm" onClick={() => openDialog(true)}>
            <Plus size={16} aria-hidden />{t('releasesPage.publish_release')}
        </Button>
    );

    return (
        <div className="space-y-6">
            <SettingsPageHeader
                icon={PackageOpen}
                title={t('releasesPage.title')}
                description={t('releasesPage.subtitle')}
                actions={<>
                    <IconButton icon={RefreshCw} label={t('common.refresh')} variant="outline" onClick={() => void loadData()} disabled={loading} spin={loading} />
                    {publishButton}
                </>}
            />

            {!releases && loading && <PageSkeleton rows={6} />}
            {!!error && !loading && <ErrorState title={t('releasesPage.load_failed')} error={error} onRetry={() => void loadData()} className={releases ? 'py-4' : undefined} />}

            {releases && (
                <>
                    <Section title={t('releasesPage.published')} description={t('releasesPage.published_desc')}>
                        {releases.length === 0 ? (
                            <EmptyState icon={PackageOpen} title={t('releasesPage.no_releases')} description={t('releasesPage.no_releases_desc')} className="rounded-lg border bg-card" />
                        ) : (
                            <div className="overflow-hidden rounded-lg border bg-card">
                                <Table>
                                    <TableHeader>
                                        <TableRow>
                                            <TableHead>{t('releasesPage.version')}</TableHead>
                                            <TableHead>{t('releasesPage.col_published')}</TableHead>
                                            <TableHead className="text-right">{t('releasesPage.st_pending')}</TableHead>
                                            <TableHead className="text-right">{t('releasesPage.col_approved')}</TableHead>
                                            <TableHead className="text-right">{t('releasesPage.col_success')}</TableHead>
                                            <TableHead className="text-right">{t('releasesPage.col_failed')}</TableHead>
                                        </TableRow>
                                    </TableHeader>
                                    <TableBody>
                                        {releases.map((r) => {
                                            const failed = r.org_status_counts?.failed ?? 0;
                                            return (
                                                <TableRow key={r.id}>
                                                    <TableCell>
                                                        <div>
                                                            <div className="font-medium">{r.version}</div>
                                                            <div className="text-xs text-muted-foreground">{t(r.is_stable ? 'releasesPage.col_stable' : 'releasesPage.prerelease')}</div>
                                                        </div>
                                                    </TableCell>
                                                    <TableCell className="whitespace-nowrap">{when(r.published_at)}</TableCell>
                                                    <TableCell className="text-right">{r.org_status_counts?.pending ?? 0}</TableCell>
                                                    <TableCell className="text-right">{r.org_status_counts?.approved ?? 0}</TableCell>
                                                    <TableCell className="text-right">{r.org_status_counts?.success ?? 0}</TableCell>
                                                    <TableCell className="text-right">
                                                        <span className={failed > 0 ? 'font-semibold text-status-critical' : undefined}>{failed}</span>
                                                    </TableCell>
                                                </TableRow>
                                            );
                                        })}
                                    </TableBody>
                                </Table>
                            </div>
                        )}
                    </Section>

                    <Section title={t('releasesPage.fleet_status')} description={t('releasesPage.fleet_desc')}
                        actions={fleet.length > 0 && (
                            <Button variant="outline" size="sm" onClick={exportCSV}>
                                <Download size={16} aria-hidden />{t('releasesPage.export_csv')}
                            </Button>
                        )}>
                        {fleet.length === 0 ? (
                            <EmptyState icon={RefreshCw} title={t('releasesPage.no_fleet')} description={t('releasesPage.no_fleet_desc')} className="rounded-lg border bg-card" />
                        ) : (
                            <div className="overflow-hidden rounded-lg border bg-card">
                                <Table>
                                    <TableHeader>
                                        <TableRow>
                                            <TableHead>{t('common.organization')}</TableHead>
                                            <TableHead>{t('releasesPage.version')}</TableHead>
                                            <TableHead>{t('releasesPage.col_status')}</TableHead>
                                            <TableHead>{t('releasesPage.col_approved_at')}</TableHead>
                                            <TableHead>{t('releasesPage.col_completed_at')}</TableHead>
                                        </TableRow>
                                    </TableHeader>
                                    <TableBody>
                                        {fleet.map((r) => (
                                            <TableRow key={`${r.org_id}-${r.version}`}>
                                                <TableCell className="font-medium sm:min-w-40">{r.org_name}</TableCell>
                                                <TableCell>{r.version || <Missing />}</TableCell>
                                                <TableCell>
                                                    <div>
                                                        <StatusBadge tone={TONES[r.status] ?? 'neutral'}>{TONES[r.status] ? t(`releasesPage.st_${r.status}`) : r.status}</StatusBadge>
                                                        {r.error_msg && <div className="mt-1 max-w-80 break-words text-xs text-status-critical">{r.error_msg}</div>}
                                                    </div>
                                                </TableCell>
                                                <TableCell className="whitespace-nowrap">{r.approved_at ? when(r.approved_at) : <Missing />}</TableCell>
                                                <TableCell className="whitespace-nowrap">{r.completed_at ? when(r.completed_at) : <Missing />}</TableCell>
                                            </TableRow>
                                        ))}
                                    </TableBody>
                                </Table>
                            </div>
                        )}
                    </Section>
                </>
            )}

            <Dialog open={dialogOpen} onOpenChange={openDialog}>
                <DialogContent className="sm:max-w-lg">
                    <DialogHeader>
                        <DialogTitle>{t('releasesPage.dialog_title')}</DialogTitle>
                    </DialogHeader>
                    <div className="space-y-4">
                        <Field label={t('releasesPage.version')} htmlFor="version" error={formErrors.version}>
                            <Input id="version" placeholder={t('releasesPage.version_ph')} value={form.version}
                                onChange={(e) => change('version', e.target.value)} aria-invalid={!!formErrors.version} />
                        </Field>
                        <Field label={t('releasesPage.artifact_url')} htmlFor="artifact_url" error={formErrors.artifact_url}>
                            <Input id="artifact_url" placeholder="https://releases.example.com/edge-v1.3.0.tar.gz" value={form.artifact_url}
                                onChange={(e) => change('artifact_url', e.target.value)} className="font-mono" aria-invalid={!!formErrors.artifact_url} />
                        </Field>
                        <Field label={t('releasesPage.sha')} htmlFor="sha256" error={formErrors.sha256_checksum}>
                            <Input id="sha256" placeholder={t('releasesPage.sha_ph')} value={form.sha256_checksum}
                                onChange={(e) => change('sha256_checksum', e.target.value)} className="font-mono" aria-invalid={!!formErrors.sha256_checksum} />
                        </Field>
                        <Field label={t('releasesPage.notes')} htmlFor="release_notes" optional>
                            <Textarea id="release_notes" placeholder={t('releasesPage.notes_ph')} value={form.release_notes}
                                onChange={(e) => change('release_notes', e.target.value)} rows={4} />
                        </Field>
                        <div className="flex items-center gap-3">
                            <Switch id="is_stable" checked={form.is_stable} onCheckedChange={(v) => change('is_stable', v)} />
                            <Label htmlFor="is_stable">{t('releasesPage.mark_stable')}</Label>
                        </div>
                    </div>
                    <DialogFooter>
                        <Button variant="outline" onClick={() => openDialog(false)}>{t('common.cancel')}</Button>
                        <Button onClick={() => void handlePublish()} disabled={publishing}>
                            {publishing ? t('releasesPage.publishing') : t('releasesPage.publish')}
                        </Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </div>
    );
};

export default ReleasesPage;
