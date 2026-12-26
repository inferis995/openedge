import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Plug } from '@/components/icons';
import { oauthApi, type OAuthAuthorization } from '@/api/oauth';
import { SettingsPageHeader } from '@/components/settings/SettingsPageHeader';
import { Button } from '@/components/ui/button';
import { EmptyState } from '@/components/ui/empty-state';
import { QueryState } from '@/components/ui/page-state';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';

const SCOPE_KEYS: Record<string, string> = { 'openedge:read': 'connectedApps.scope_read', 'openedge:write': 'connectedApps.scope_write' };

/**
 * The other half of the consent screen.
 *
 * A user approves a client once, in a browser window that then closes. Without
 * this page that decision is unreviewable and unrevocable: the grant lives in
 * a table nobody can see, and taking it back means a SQL statement.
 */
const ConnectedAppsPage = () => {
    const { t, i18n } = useTranslation();
    const queryClient = useQueryClient();
    const { data, isLoading, error, refetch } = useQuery({ queryKey: ['oauth-authorizations'], queryFn: oauthApi.listAuthorizations });
    const items: OAuthAuthorization[] = data?.items ?? [];

    const revoke = useMutation({
        mutationFn: (clientID: string) => oauthApi.revokeAuthorization(clientID),
        onSuccess: (res) => {
            // A token already handed out lives until it expires: said here, or
            // the user finds out by himself.
            const minutes = Math.ceil((res.access_token_ttl_seconds || 3600) / 60);
            showApiSuccess(t('connectedApps.revoked'), t('connectedApps.revoked_note', { minutes }));
            void queryClient.invalidateQueries({ queryKey: ['oauth-authorizations'] });
        },
        onError: (e) => showApiError(e, t('connectedApps.revoke_failed')),
    });
    const askRevoke = async (a: OAuthAuthorization) => {
        if (await confirmAction({
            title: t('connectedApps.confirm_title', { name: a.client_name }),
            description: `${t('connectedApps.confirm_desc1')} ${t('connectedApps.confirm_desc2')}`,
            confirmLabel: t('connectedApps.revoke_action'),
            destructive: true,
        })) revoke.mutate(a.client_id);
    };

    const fmt = (iso: string) => new Date(iso).toLocaleString(i18n.language, { dateStyle: 'medium', timeStyle: 'short' });
    const scopes = (scope: string) => scope.split(/\s+/).filter(Boolean).map((s) => (SCOPE_KEYS[s] ? t(SCOPE_KEYS[s]) : s));

    return (
        <div className="space-y-6">
            <SettingsPageHeader title={t('nav.connected_apps')} description={t('connectedApps.subtitle')} />
            <QueryState isLoading={isLoading} error={data ? undefined : error} onRetry={() => void refetch()}>
                <div className="overflow-hidden rounded-lg border bg-card">
                    {items.length === 0 ? (
                        <EmptyState icon={Plug} title={t('settingsUx.empty.apps_title')} description={t('settingsUx.empty.apps_desc')} />
                    ) : (
                        <Table>
                            <TableHeader>
                                <TableRow>
                                    <TableHead>{t('connectedApps.col_app')}</TableHead>
                                    <TableHead>{t('connectedApps.col_scope')}</TableHead>
                                    <TableHead>{t('connectedApps.col_authorized')}</TableHead>
                                    <TableHead>{t('connectedApps.col_last_access')}</TableHead>
                                    <TableHead className="w-0"><span className="sr-only">{t('common.actions')}</span></TableHead>
                                </TableRow>
                            </TableHeader>
                            <TableBody>
                                {items.map((a) => (
                                    <TableRow key={a.client_id}>
                                        <TableCell className="align-top">
                                            <div className="min-w-0">
                                                <p className="font-medium">{a.client_name}</p>
                                                <p className="font-mono text-xs text-muted-foreground" title={a.client_id}>{a.client_id.slice(0, 12)}…</p>
                                            </div>
                                        </TableCell>
                                        <TableCell className="align-top"><div>{scopes(a.scope).map((s) => <p key={s}>{s}</p>)}</div></TableCell>
                                        <TableCell className="align-top">{fmt(a.authorized_at)}</TableCell>
                                        <TableCell className="align-top">{fmt(a.last_issued_at)}</TableCell>
                                        <TableCell className="align-top">
                                            <Button variant="outline" size="sm" disabled={revoke.isPending} onClick={() => void askRevoke(a)}>{t('connectedApps.revoke_action')}</Button>
                                        </TableCell>
                                    </TableRow>
                                ))}
                            </TableBody>
                        </Table>
                    )}
                </div>
            </QueryState>
        </div>
    );
};

export default ConnectedAppsPage;
