import { useEffect, useState } from 'react';
import { updatesApi, OrgUpdateStatus } from '@/api/updates';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Button } from '@/components/ui/button';
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { IconButton } from '@/components/ui/icon-button';
import { X, PackageOpen, RefreshCw, AlertCircle, RotateCcw, type IconType } from '@/components/icons';
import { toast } from 'sonner';
import { useTranslation } from 'react-i18next';

const UpdateNotificationBanner = () => {
    const { t } = useTranslation();
    const { isAdmin } = useAuthStore();
    const { selectedOrgId } = useNavigationStore();
    const [status, setStatus] = useState<OrgUpdateStatus | null>(null);
    const [dialogOpen, setDialogOpen] = useState(false);
    const [approving, setApproving] = useState(false);
    const [dismissed, setDismissed] = useState(false);

    useEffect(() => {
        if (!isAdmin() || !selectedOrgId) return;
        const fetchUpdate = async () => {
            try {
                const s = await updatesApi.getOrgUpdate(selectedOrgId);
                setStatus(s);
            } catch {
                // silently ignore — banner is best-effort
            }
        };
        fetchUpdate();
        const interval = setInterval(fetchUpdate, 5 * 60 * 1000); // re-poll every 5 min
        return () => clearInterval(interval);
    }, [isAdmin, selectedOrgId]);

    if (!status?.available || dismissed) return null;
    if (status.status === 'success') return null;

    const handleApprove = async () => {
        if (!selectedOrgId || !status.release_id) return;
        setApproving(true);
        try {
            await updatesApi.approveUpdate(selectedOrgId, status.release_id);
            toast.success(t('updateBanner.approved_ok', { version: status.version }));
            setDialogOpen(false);
            setStatus(s => s ? { ...s, approved: true, status: 'approved' } : s);
        } catch {
            toast.error(t('updateBanner.approve_failed'));
        } finally {
            setApproving(false);
        }
    };

    let bannerClass: string;
    let iconClass: string;
    let Icon: IconType;
    let message: string;
    let actionLabel = '';
    let showAction: boolean;

    switch (status.status) {
        case 'pending':
            bannerClass = 'border-status-warning/35 bg-status-warning/10';
            iconClass = 'text-status-warning';
            Icon = PackageOpen;
            message = t('updateBanner.available', { version: status.version });
            actionLabel = t('updateBanner.review');
            showAction = true;
            break;
        case 'approved':
        case 'updating':
            bannerClass = 'border-status-info/35 bg-status-info/10';
            iconClass = 'text-status-info animate-spin';
            Icon = RefreshCw;
            message = t('updateBanner.in_progress', { version: status.version });
            showAction = false;
            break;
        case 'failed':
            bannerClass = 'border-status-critical/35 bg-status-critical/10';
            iconClass = 'text-status-critical';
            Icon = AlertCircle;
            message = t('updateBanner.failed', { version: status.version });
            actionLabel = t('updateBanner.details');
            showAction = true;
            break;
        case 'rolled_back':
            bannerClass = 'border-status-warning/35 bg-status-warning/10';
            iconClass = 'text-status-warning';
            Icon = RotateCcw;
            message = t('updateBanner.rolled_back', { version: status.version });
            actionLabel = t('updateBanner.details');
            showAction = true;
            break;
        default:
            return null;
    }

    return (
        <>
            <div className={`print:hidden flex items-center gap-3 border-b px-4 py-1.5 text-sm ${bannerClass}`} role="status">
                <Icon className={`size-4 shrink-0 ${iconClass}`} aria-hidden />
                <span className="flex-1">{message}</span>
                {showAction && (
                    <Button size="sm" variant="outline" onClick={() => setDialogOpen(true)}>{actionLabel}</Button>
                )}
                <IconButton icon={X} size="sm" label={t('updateBanner.dismiss')} onClick={() => setDismissed(true)} />
            </div>

            <Dialog open={dialogOpen} onOpenChange={setDialogOpen}>
                <DialogContent className="max-w-lg">
                    <DialogHeader>
                        <DialogTitle>{t('updateBanner.dialog_title', { version: status.version })}</DialogTitle>
                    </DialogHeader>
                    <div className="space-y-4">
                        {status.status === 'failed' && status.error_msg && (
                            <Alert variant="destructive">
                                <AlertCircle aria-hidden />
                                <AlertTitle>{t('updateBanner.error')}</AlertTitle>
                                <AlertDescription className="break-words">{status.error_msg}</AlertDescription>
                            </Alert>
                        )}
                        {status.status === 'rolled_back' && (
                            <Alert variant="warning">
                                <RotateCcw aria-hidden />
                                <AlertTitle>{t('updateBanner.rolled_back_desc')}</AlertTitle>
                                {status.error_msg && <AlertDescription className="break-words">{status.error_msg}</AlertDescription>}
                            </Alert>
                        )}
                        {status.release_notes && (
                            <div>
                                <p className="text-sm font-semibold mb-1">{t('updateBanner.notes')}</p>
                                <div className="whitespace-pre-wrap rounded-md bg-muted p-3 text-sm">{status.release_notes}</div>
                            </div>
                        )}
                        {status.sha256 && (
                            <div>
                                <p className="mb-1 text-xs text-muted-foreground">{t('updateBanner.sha')}</p>
                                <p className="break-all rounded-md bg-muted p-2 font-mono text-xs">{status.sha256}</p>
                            </div>
                        )}
                        {(status.status === 'pending' || status.status === 'failed' || status.status === 'rolled_back') && (
                            <div className="flex justify-end gap-2 pt-2 border-t">
                                <Button variant="outline" onClick={() => setDialogOpen(false)}>{t('common.cancel')}</Button>
                                <Button onClick={handleApprove} disabled={approving}>
                                    {approving && <RefreshCw className="size-4 animate-spin" aria-hidden />}
                                    {t('updateBanner.approve')}
                                </Button>
                            </div>
                        )}
                    </div>
                </DialogContent>
            </Dialog>
        </>
    );
};

export default UpdateNotificationBanner;
