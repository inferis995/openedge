import { useState, type FormEvent } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Plus, Users } from '@/components/icons';
import { protocolServersApi, type EndpointUser } from '@/api/protocolServers';
import { RowActions } from '@/components/table/RowActions';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { Field, PasswordInput } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { QueryState } from '@/components/ui/page-state';
import { Switch } from '@/components/ui/switch';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Section } from '@/components/verticals/kit';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';

const KEY = ['protocol-servers', 'users'];

export function UsersTab() {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const q = useQuery({ queryKey: KEY, queryFn: protocolServersApi.users });
    const [editing, setEditing] = useState<EndpointUser | 'new' | null>(null);
    const users = q.data ?? [];
    const remove = async (u: EndpointUser) => {
        if (!(await confirmAction({ title: t('protocolServers.users.delete_confirm', { name: u.username }), description: t('protocolServers.users.delete_desc'), destructive: true }))) return;
        try {
            await protocolServersApi.deleteUser(u.id);
            await qc.invalidateQueries({ queryKey: KEY });
        } catch (e) {
            showApiError(e);
        }
    };
    const add = <Button onClick={() => setEditing('new')}><Plus size={16} aria-hidden /> {t('protocolServers.users.new')}</Button>;
    return (
        <Section title={t('protocolServers.users.title')} description={t('protocolServers.users.hint')} actions={users.length > 0 ? add : undefined}>
            <QueryState isLoading={q.isLoading} error={q.data ? undefined : q.error} onRetry={() => void q.refetch()}>
                <div className="overflow-hidden rounded-lg border bg-card">
                    {users.length === 0 ? <EmptyState icon={Users} title={t('protocolServers.users.empty')} description={t('protocolServers.users.empty_desc')} action={add} /> : (
                        <Table>
                            <TableHeader>
                                <TableRow>
                                    <TableHead>{t('protocolServers.users.username')}</TableHead>
                                    <TableHead>{t('protocolServers.users.rights')}</TableHead>
                                    <TableHead>{t('common.created_at')}</TableHead>
                                    <TableHead className="w-0"><span className="sr-only">{t('common.actions')}</span></TableHead>
                                </TableRow>
                            </TableHeader>
                            <TableBody>
                                {users.map((u) => (
                                    <TableRow key={u.id}>
                                        <TableCell className="font-medium">{u.username}</TableCell>
                                        <TableCell>{u.can_write ? t('protocolServers.users.can_write') : t('protocolServers.users.read_only')}</TableCell>
                                        <TableCell>{new Date(u.created_at).toLocaleDateString(i18n.language)}</TableCell>
                                        <TableCell>
                                            <RowActions label={u.username} actions={[
                                                { id: 'edit', label: t('common.edit'), onSelect: () => setEditing(u) },
                                                { id: 'delete', label: t('protocolServers.users.delete'), destructive: true, separatorBefore: true, onSelect: () => void remove(u) },
                                            ]} />
                                        </TableCell>
                                    </TableRow>
                                ))}
                            </TableBody>
                        </Table>
                    )}
                </div>
            </QueryState>
            {editing && <UserDialog user={editing === 'new' ? undefined : editing} onClose={() => setEditing(null)} />}
        </Section>
    );
}

function UserDialog({ user, onClose }: { user?: EndpointUser; onClose: () => void }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [username, setUsername] = useState(user?.username ?? '');
    const [password, setPassword] = useState('');
    const [canWrite, setCanWrite] = useState(user?.can_write ?? false);
    const [busy, setBusy] = useState(false);
    const save = async (e: FormEvent) => {
        e.preventDefault();
        setBusy(true);
        try {
            await protocolServersApi.saveUser({ username, password, can_write: canWrite });
            await qc.invalidateQueries({ queryKey: KEY });
            showApiSuccess(t('protocolServers.saved'));
            onClose();
        } catch (err) {
            showApiError(err);
        } finally {
            setBusy(false);
        }
    };
    return (
        <Dialog open onOpenChange={(o) => { if (!o) onClose(); }}>
            <DialogContent className="max-w-md">
                <DialogHeader>
                    <DialogTitle>{user ? t('protocolServers.users.edit_title', { name: user.username }) : t('protocolServers.users.new')}</DialogTitle>
                    <DialogDescription>{t('protocolServers.users.form_desc')}</DialogDescription>
                </DialogHeader>
                <form className="space-y-4" onSubmit={(e) => void save(e)}>
                    {!user && (
                        <Field label={t('protocolServers.users.username')} htmlFor="ps-user">
                            <Input id="ps-user" value={username} autoComplete="off" autoFocus onChange={(e) => setUsername(e.target.value)} />
                        </Field>
                    )}
                    <Field label={t('protocolServers.users.password')} htmlFor="ps-pass" hint={user ? t('protocolServers.users.password_keep') : t('protocolServers.users.password_hint')}>
                        <PasswordInput id="ps-pass" value={password} autoComplete="new-password" onChange={(e) => setPassword(e.target.value)} />
                    </Field>
                    <label className="flex items-center gap-3 text-sm"><Switch id="ps-write" checked={canWrite} onCheckedChange={setCanWrite} /> {t('protocolServers.users.can_write_label')}</label>
                    <DialogFooter>
                        <Button type="button" variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                        <Button type="submit" disabled={!username || busy}>{t('protocolServers.save')}</Button>
                    </DialogFooter>
                </form>
            </DialogContent>
        </Dialog>
    );
}
