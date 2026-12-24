import { useState } from 'react';
import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query';
import { Plug, Trash2, AlertTriangle, ShieldCheck } from '@/components/icons';
import { useTranslation } from 'react-i18next';

import { oauthApi, OAuthAuthorization, describeScope } from '@/api/oauth';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';

import { Button } from '@/components/ui/button';
import { Badge } from '@/components/ui/badge';
import {
    Table, TableBody, TableCell, TableHead, TableHeader, TableRow,
} from '@/components/ui/table';
import {
    Dialog, DialogContent, DialogHeader, DialogTitle, DialogDescription, DialogFooter,
} from '@/components/ui/dialog';
import { SettingsPageHeader } from '@/components/settings/SettingsPageHeader';
import { EmptyState } from '@/components/ui/empty-state';
import { QueryState } from '@/components/ui/page-state';

/**
 * The other half of the consent screen.
 *
 * A user approves a client once, in a browser window that then closes. Without
 * this page that decision is unreviewable and unrevocable — the grant lives in
 * a table nobody can see, and taking it back means a SQL statement.
 */
const ConnectedAppsPage = () => {
    const { t, i18n } = useTranslation();
    const queryClient = useQueryClient();
    const [toRevoke, setToRevoke] = useState<OAuthAuthorization | null>(null);

    const { data, isLoading, error, refetch } = useQuery({
        queryKey: ['oauth-authorizations'],
        queryFn: oauthApi.listAuthorizations,
    });
    const items: OAuthAuthorization[] = data?.items ?? [];

    const revokeMutation = useMutation({
        mutationFn: (clientID: string) => oauthApi.revokeAuthorization(clientID),
        onSuccess: (res) => {
            // Quote the API's own caveat rather than saying "revocato" and
            // leaving the user to discover the hour for themselves.
            showApiSuccess(
                t('connectedApps.revoked', { note: res.note }),
            );
            setToRevoke(null);
            queryClient.invalidateQueries({ queryKey: ['oauth-authorizations'] });
        },
        onError: (e) => showApiError(e, t('connectedApps.revoke_failed')),
    });

    const fmt = (iso: string) =>
        new Date(iso).toLocaleString(i18n.language, { dateStyle: 'medium', timeStyle: 'short' });

    return (
        <div className="space-y-6">
            <SettingsPageHeader
                title={t('nav.connected_apps')}
                icon={Plug}
                description={t('connectedApps.subtitle')}
            />

            <QueryState isLoading={isLoading} error={error} onRetry={() => void refetch()}>
                {items.length === 0 ? (
                    <EmptyState icon={ShieldCheck} className="rounded-lg border bg-card"
                        title={t('settingsUx.empty.apps_title')} description={t('settingsUx.empty.apps_desc')} />
                ) : (
                    <div className="rounded-lg border bg-card">
                    <Table>
                        <TableHeader>
                            <TableRow>
                                <TableHead>{t('connectedApps.col_app')}</TableHead>
                                <TableHead>{t('connectedApps.col_scope')}</TableHead>
                                <TableHead>{t('connectedApps.col_authorized')}</TableHead>
                                <TableHead>{t('connectedApps.col_last_access')}</TableHead>
                                <TableHead className="w-16" />
                            </TableRow>
                        </TableHeader>
                        <TableBody>
                            {items.map((a) => (
                                <TableRow key={a.client_id}>
                                    <TableCell>
                                        <div className="font-medium">{a.client_name}</div>
                                        <code className="text-xs text-muted-foreground">{a.client_id.slice(0, 12)}…</code>
                                    </TableCell>
                                    <TableCell>
                                        <div className="flex flex-col gap-1">
                                            {describeScope(a.scope).map((s) => (
                                                <Badge key={s} variant="outline" className="w-fit font-normal">{s}</Badge>
                                            ))}
                                        </div>
                                    </TableCell>
                                    <TableCell className="text-muted-foreground">{fmt(a.authorized_at)}</TableCell>
                                    <TableCell className="text-muted-foreground">{fmt(a.last_issued_at)}</TableCell>
                                    <TableCell>
                                        <div className="flex justify-end">
                                            <Button variant="ghost" size="icon" onClick={() => setToRevoke(a)} aria-label={t('connectedApps.revoke_action')}>
                                                <Trash2 size={16} className="text-destructive" />
                                            </Button>
                                        </div>
                                    </TableCell>
                                </TableRow>
                            ))}
                        </TableBody>
                    </Table>
                    </div>
                )}
            </QueryState>

            <Dialog open={!!toRevoke} onOpenChange={(o) => !o && setToRevoke(null)}>
                <DialogContent>
                    <DialogHeader>
                        <DialogTitle className="flex items-center gap-2">
                            <AlertTriangle size={18} className="text-destructive" />
                            {t('connectedApps.confirm_title', { name: toRevoke?.client_name })}
                        </DialogTitle>
                        <DialogDescription asChild>
                            <div className="space-y-2">
                                <p>
                                    {t('connectedApps.confirm_desc1')}
                                </p>
                                <p>
                                    {t('connectedApps.confirm_desc2')}
                                </p>
                            </div>
                        </DialogDescription>
                    </DialogHeader>
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setToRevoke(null)}>{t('common.cancel')}</Button>
                        <Button variant="destructive" disabled={revokeMutation.isPending}
                            onClick={() => toRevoke && revokeMutation.mutate(toRevoke.client_id)}>
                            {t('connectedApps.revoke_action')}
                        </Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </div>
    );
};

export default ConnectedAppsPage;
