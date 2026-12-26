import { useState, useEffect, useMemo, useRef, type FormEvent, type ReactNode } from 'react';
import { Link } from 'react-router-dom';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { Plus, Search, Users } from '@/components/icons';
import { areasApi } from '@/api/areas';
import apiClient from '@/api/client';
import { sitesApi } from '@/api/sites';
import { usersApi, type CreateUserRequest, type UpdateUserRequest, type User } from '@/api/users';
import { SettingsPageHeader } from '@/components/settings/SettingsPageHeader';
import { RowActions, type RowAction } from '@/components/table/RowActions';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { DataTablePagination } from '@/components/ui/data-table';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { Field, PasswordInput } from '@/components/ui/field';
import { SearchInput, Toolbar } from '@/components/ui/filters';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { QueryState } from '@/components/ui/page-state';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { StatusBadge } from '@/components/ui/status-badge';
import { Switch } from '@/components/ui/switch';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { usePagination } from '@/hooks/useDataTable';
import { useOrganizations } from '@/hooks/useOrganizations';
import { showApiError } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { useAuthStore } from '@/stores/useAuthStore';
import { Site, Area } from '@/types';

type Role = User['role'];

// ---------- which sites and areas a user sees ----------

interface ScopeSelectorProps {
    orgId: number | null;
    selectedSiteIds: number[];
    selectedAreaIds: number[];
    onSiteIdsChange: (ids: number[]) => void;
    onAreaIdsChange: (ids: number[]) => void;
}

function ScopeList({ title, all, loading, empty, items, selected, onToggle }: {
    title: string;
    /** What choosing nothing means. */
    all: string;
    loading: string | false;
    empty: string;
    items: { id: number; name: string }[];
    selected: number[];
    onToggle: (id: number, on: boolean) => void;
}) {
    return (
        <fieldset className="min-w-0">
            <legend className="text-sm font-medium">{title}</legend>
            <p className="pb-1.5 text-xs text-muted-foreground">{all}</p>
            {loading || items.length === 0
                ? <p className="text-sm text-muted-foreground">{loading || empty}</p>
                : (
                    <div className="grid gap-x-4 sm:grid-cols-2">
                        {items.map((i) => (
                            <label key={i.id} className="flex min-w-0 cursor-pointer items-center gap-2 py-1 text-sm max-sm:py-2">
                                <Checkbox checked={selected.includes(i.id)} onCheckedChange={(v) => onToggle(i.id, !!v)} />
                                <span className="min-w-0 truncate" title={i.name}>{i.name}</span>
                            </label>
                        ))}
                    </div>
                )}
        </fieldset>
    );
}

const ScopeSelector = ({
    orgId,
    selectedSiteIds,
    selectedAreaIds,
    onSiteIdsChange,
    onAreaIdsChange,
}: ScopeSelectorProps) => {
    const { t } = useTranslation();
    // Sites of the organization and areas of the selected sites, as queries:
    // the effects that fetched them into local state are what react-hooks 7
    // flags, and a query also caches them between openings of the dialog.
    const sitesQuery = useQuery({
        queryKey: ['scope-sites', orgId],
        queryFn: () => sitesApi.getByOrg(orgId as number),
        enabled: !!orgId,
    });
    const siteKey = selectedSiteIds.join(',');
    const areasQuery = useQuery({
        queryKey: ['scope-areas', siteKey],
        queryFn: async () => (await Promise.all(selectedSiteIds.map((sid) => areasApi.getAll(sid)))).flat(),
        enabled: selectedSiteIds.length > 0,
    });
    const sites: Site[] = orgId ? (sitesQuery.data ?? []) : [];
    const areas: Area[] = selectedSiteIds.length > 0 ? (areasQuery.data ?? []) : [];
    const loadingSites = !!orgId && sitesQuery.isLoading;
    const loadingAreas = selectedSiteIds.length > 0 && areasQuery.isLoading;

    // A different organization empties the site and area choice; different
    // sites empty the area choice. Only on a CHANGE: these effects used to run
    // on mount too, so opening an existing user's edit dialog wiped the sites
    // and areas they were restricted to, and saving removed the restriction.
    const prevOrg = useRef(orgId);
    const prevSites = useRef(siteKey);
    useEffect(() => {
        if (prevOrg.current === orgId) return;
        prevOrg.current = orgId;
        onSiteIdsChange([]);
        onAreaIdsChange([]);
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [orgId]);
    useEffect(() => {
        if (prevSites.current === siteKey) return;
        prevSites.current = siteKey;
        onAreaIdsChange([]);
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [siteKey]);

    const toggleSite = (siteId: number, checked: boolean) => {
        onSiteIdsChange(checked ? [...selectedSiteIds, siteId] : selectedSiteIds.filter((id) => id !== siteId));
    };

    const toggleArea = (areaId: number, checked: boolean) => {
        onAreaIdsChange(checked ? [...selectedAreaIds, areaId] : selectedAreaIds.filter((id) => id !== areaId));
    };

    if (!orgId) return null;

    return (
        <>
            <ScopeList title={t('usersPage.scope_sites')} all={t('usersPage.scope_all_sites')} loading={loadingSites && t('usersPage.loading_sites')}
                empty={t('usersPage.no_sites')} items={sites} selected={selectedSiteIds} onToggle={toggleSite} />
            {selectedSiteIds.length > 0 && <p className="text-xs text-muted-foreground">{t('plantScope.user_hint')}</p>}
            {selectedSiteIds.length > 0 && (
                <ScopeList title={t('usersPage.scope_areas')} all={t('usersPage.scope_all_areas')} loading={loadingAreas && t('usersPage.loading_areas')}
                    empty={t('usersPage.no_areas')} items={areas} selected={selectedAreaIds} onToggle={toggleArea} />
            )}
        </>
    );
};

// ---------- new and edit ----------

/** A new user (`user` null) or the changes to one. */
function UserDialog({ user, onClose, onSaved }: { user: User | null; onClose: () => void; onSaved: () => void }) {
    const { t } = useTranslation();
    const { user: currentUser, isGlobalAdmin } = useAuthStore();
    const { organizations, isLoading: orgsLoading } = useOrganizations();
    const [tried, setTried] = useState(false);
    const [saving, setSaving] = useState(false);
    const [username, setUsername] = useState('');
    const [password, setPassword] = useState('');
    const [role, setRole] = useState<Role>(user?.role ?? 'user');
    const [fullName, setFullName] = useState(user?.full_name || '');
    const [orgId, setOrgId] = useState<number | null>(user ? user.org_id : currentUser?.org_id ?? null);
    const [canWrite, setCanWrite] = useState(user?.i3x_write ?? false);
    const [siteIds, setSiteIds] = useState<number[]>(user?.site_ids ?? []);
    const [areaIds, setAreaIds] = useState<number[]>(user?.area_ids ?? []);

    const usernameError = !user && username.trim() === '' ? t('settingsUx.users.err_username') : undefined;
    // An empty password is an error for a new user, "leave it as it is" for an existing one.
    const passwordError = password.length < 12 && !(user && password === '') ? t('settingsUx.users.err_password') : undefined;
    const shownPasswordError = tried || password !== '' ? passwordError : undefined;
    const id = (name: string) => (user ? `edit-${name}` : name);

    const save = async (e: FormEvent) => {
        e.preventDefault();
        setTried(true);
        if (usernameError || passwordError) return;
        setSaving(true);
        const common = {
            role,
            full_name: fullName,
            org_id: orgId,
            i3x_write: role === 'admin' ? true : canWrite,
            site_ids: siteIds,
            area_ids: areaIds,
        };
        try {
            if (user) {
                const req: UpdateUserRequest = { ...common };
                if (password) req.password = password;
                await usersApi.update(user.id, req);
                toast.success(t('settingsUx.users.updated', { name: user.username }));
            } else {
                const req: CreateUserRequest = { ...common, username: username.trim(), password };
                await usersApi.create(req);
                toast.success(t('settingsUx.users.created', { name: req.username }));
            }
            onSaved();
            onClose();
        } catch (err: unknown) {
            const status = (err as { response?: { status?: number } }).response?.status;
            if (!user && status === 409) toast.error(t('usersPage.username_exists'));
            else showApiError(err);
        } finally {
            setSaving(false);
        }
    };

    return (
        <Dialog open onOpenChange={(v) => { if (!v) onClose(); }}>
            <DialogContent className="max-w-xl">
                <DialogHeader>
                    <DialogTitle>{user ? t('usersPage.edit_title', { name: user.full_name || user.username }) : t('usersPage.create_title')}</DialogTitle>
                    <DialogDescription>{user ? t('usersPage.edit_desc', { name: user.username }) : t('settingsUx.users.create_desc')}</DialogDescription>
                </DialogHeader>
                <form className="space-y-5" noValidate onSubmit={(e) => void save(e)}>
                    <div className="grid gap-4 sm:grid-cols-2">
                        {!user && (
                            <Field label={t('usersPage.username')} htmlFor="username" error={tried ? usernameError : undefined}>
                                <Input id="username" value={username} onChange={(e) => setUsername(e.target.value)} autoComplete="off"
                                    placeholder={t('usersPage.username_placeholder')} aria-invalid={tried && !!usernameError} />
                            </Field>
                        )}
                        <Field label={t('usersPage.full_name')} htmlFor={id('fullname')}>
                            <Input id={id('fullname')} value={fullName} onChange={(e) => setFullName(e.target.value)} placeholder={t('usersPage.full_name_placeholder')} />
                        </Field>
                        <Field label={user ? t('usersPage.new_password') : t('usersPage.password')} htmlFor={id('password')} error={shownPasswordError}
                            hint={user ? t('usersPage.new_password_placeholder') : t('settingsUx.users.password_help')} className={user ? undefined : 'sm:col-span-2'}>
                            <PasswordInput id={id('password')} value={password} onChange={(e) => setPassword(e.target.value)} autoComplete="new-password" aria-invalid={!!shownPasswordError} />
                        </Field>
                        <Field label={t('usersPage.role')} htmlFor={id('role')} hint={t(`usersPage.role_help_${role}`)}>
                            <Select value={role} onValueChange={(v) => setRole(v as Role)}>
                                <SelectTrigger id={id('role')}><SelectValue placeholder={t('usersPage.select_role')} /></SelectTrigger>
                                <SelectContent>
                                    <SelectItem value="user">{t('nav.user_role')}</SelectItem>
                                    <SelectItem value="admin">{t('nav.admin_role')}</SelectItem>
                                    {/* Runs OT security assessments where assigned (docs/modules/ASSESSMENT.md). */}
                                    <SelectItem value="assessor">{t('asm.role_assessor')}</SelectItem>
                                </SelectContent>
                            </Select>
                        </Field>
                        <Field label={t('common.organization')} htmlFor={id('org')}>
                            <Select value={orgId?.toString() || 'global'} onValueChange={(v) => setOrgId(v === 'global' ? null : parseInt(v))}>
                                <SelectTrigger id={id('org')}><SelectValue placeholder={t('common.select_organization')} /></SelectTrigger>
                                <SelectContent>
                                    {isGlobalAdmin() && <SelectItem value="global">{t('usersPage.global_admin_option')}</SelectItem>}
                                    {!orgsLoading && organizations.map((org) => <SelectItem key={org.id} value={org.id.toString()}>{org.name}</SelectItem>)}
                                </SelectContent>
                            </Select>
                        </Field>
                    </div>
                    {(orgId || role !== 'admin') && (
                        <div className="space-y-5 border-t pt-5">
                            <ScopeSelector orgId={orgId} selectedSiteIds={siteIds} selectedAreaIds={areaIds} onSiteIdsChange={setSiteIds} onAreaIdsChange={setAreaIds} />
                            {role !== 'admin' && (
                                <div className="flex items-start justify-between gap-6">
                                    <div className="space-y-0.5">
                                        <Label htmlFor="i3x-write">{t('usersPage.write_permission')}</Label>
                                        <p className="text-xs text-muted-foreground">{t('settingsUx.users.write_help')}</p>
                                    </div>
                                    <Switch id="i3x-write" checked={canWrite} onCheckedChange={setCanWrite} className="shrink-0" />
                                </div>
                            )}
                        </div>
                    )}
                    <DialogFooter>
                        <Button type="button" variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                        <Button type="submit" disabled={saving || (!!user && !!passwordError)}>{user ? t('usersPage.save_changes') : t('usersPage.create')}</Button>
                    </DialogFooter>
                </form>
            </DialogContent>
        </Dialog>
    );
}

// ---------- permissions ----------

/** The rights a plain user can be given, in the order of the editor, with what each one opens. */
const PERMISSIONS = [
    { key: 'can_write_tags', group: 'plant' },
    { key: 'can_ack_alarms', group: 'plant' },
    { key: 'can_manage_recipes', group: 'production' },
    { key: 'can_manage_shifts', group: 'production' },
    { key: 'can_export_data', group: 'data' },
    { key: 'can_export_config', group: 'data' },
    { key: 'can_manage_reports', group: 'data' },
    { key: 'can_view_audit', group: 'admin' },
    { key: 'can_download_installer', group: 'admin' },
] as const;
type PermKey = typeof PERMISSIONS[number]['key'];
type Perms = Record<PermKey, boolean>;
const PERM_GROUPS = ['plant', 'production', 'data', 'admin'] as const;

/** What a user who is not an administrator may do. Opened with the rights already read. */
function PermissionsDialog({ user, loaded, onClose }: { user: User; loaded: Perms; onClose: () => void }) {
    const { t } = useTranslation();
    const [perms, setPerms] = useState<Perms>(loaded);
    const [saving, setSaving] = useState(false);
    const dirty = PERMISSIONS.some((p) => perms[p.key] !== loaded[p.key]);
    const save = async () => {
        setSaving(true);
        try {
            await apiClient.put(`/users/${user.id}/permissions`, perms);
            toast.success(t('settingsUx.users.perms_saved', { name: user.username }));
            onClose();
        } catch (e) {
            showApiError(e);
        } finally {
            setSaving(false);
        }
    };
    return (
        <Dialog open onOpenChange={(v) => { if (!v) onClose(); }}>
            <DialogContent className="max-w-xl">
                <DialogHeader>
                    <DialogTitle>{t('usersPage.perms_title', { name: user.full_name || user.username })}</DialogTitle>
                    <DialogDescription>{t('settingsUx.users.perms_desc')}</DialogDescription>
                </DialogHeader>
                <div className="space-y-5">
                    {PERM_GROUPS.map((g) => (
                        <fieldset key={g}>
                            <legend className="pb-1 text-sm font-semibold">{t(`settingsUx.perm_group.${g}`)}</legend>
                            <div className="divide-y border-y">
                                {PERMISSIONS.filter((p) => p.group === g).map((p) => (
                                    <label key={p.key} htmlFor={`perm-${p.key}`} className="flex cursor-pointer items-start justify-between gap-6 py-2.5">
                                        <span>
                                            <span className="block text-sm font-medium">{t(`settingsUx.perm.${p.key}.title`)}</span>
                                            <span className="block text-xs text-muted-foreground">{t(`settingsUx.perm.${p.key}.desc`)}</span>
                                        </span>
                                        <Switch id={`perm-${p.key}`} checked={perms[p.key]} className="mt-0.5 shrink-0"
                                            onCheckedChange={(v) => setPerms((prev) => ({ ...prev, [p.key]: v }))} />
                                    </label>
                                ))}
                            </div>
                        </fieldset>
                    ))}
                </div>
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                    <Button onClick={() => void save()} disabled={saving || !dirty}>{saving ? t('usersPage.saving') : t('usersPage.save_permissions')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

// ---------- the page ----------

type RoleFilter = 'all' | Role;
type StatusFilter = 'all' | 'locked' | 'mfa_on' | 'mfa_off';

const isLocked = (u: User) => !!u.locked_until && new Date(u.locked_until).getTime() > Date.now();

const Second = ({ children }: { children: ReactNode }) => <p className="text-xs text-muted-foreground">{children}</p>;

const UsersPage = () => {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const { user: currentUser, isGlobalAdmin } = useAuthStore();
    const showOrg = isGlobalAdmin();

    const usersQuery = useQuery({ queryKey: ['users'], queryFn: usersApi.list });
    const users = useMemo(() => usersQuery.data ?? [], [usersQuery.data]);
    const refresh = () => qc.invalidateQueries({ queryKey: ['users'] });

    const [search, setSearch] = useState('');
    const [roleFilter, setRoleFilter] = useState<RoleFilter>('all');
    const [statusFilter, setStatusFilter] = useState<StatusFilter>('all');
    const filtered = useMemo(() => {
        const q = search.trim().toLowerCase();
        return users.filter((u) => {
            if (q && ![u.username, u.full_name, u.org_name ?? ''].some((v) => (v ?? '').toLowerCase().includes(q))) return false;
            if (roleFilter !== 'all' && u.role !== roleFilter) return false;
            if (statusFilter === 'locked' && !isLocked(u)) return false;
            if (statusFilter === 'mfa_on' && !u.mfa_enabled) return false;
            if (statusFilter === 'mfa_off' && u.mfa_enabled) return false;
            return true;
        });
    }, [users, search, roleFilter, statusFilter]);
    const pager = usePagination(filtered, 25);
    const filtering = search !== '' || roleFilter !== 'all' || statusFilter !== 'all';

    // `user` null: a new one.
    const [editor, setEditor] = useState<{ user: User | null } | null>(null);
    const [permsOf, setPermsOf] = useState<{ user: User; loaded: Perms } | null>(null);

    const openPermsDialog = async (user: User) => {
        try {
            const r = await apiClient.get<Partial<Perms>>(`/users/${user.id}/permissions`);
            setPermsOf({ user, loaded: Object.fromEntries(PERMISSIONS.map((p) => [p.key, !!r.data?.[p.key]])) as Perms });
        } catch (e) {
            showApiError(e);
        }
    };

    const handleDelete = async (user: User) => {
        if (user.id === currentUser?.id) {
            toast.error(t('usersPage.cannot_delete_self'));
            return;
        }
        if (!(await confirmAction({
            title: t('ask.delete_user', { name: user.username }),
            description: t('ask.delete_user_desc'),
            destructive: true,
        }))) return;
        try {
            await usersApi.delete(user.id);
            toast.success(t('settingsUx.users.deleted', { name: user.username }));
            void refresh();
        } catch (err) {
            showApiError(err);
        }
    };

    const handleUnlock = async (user: User) => {
        if (!(await confirmAction({
            title: t('settingsUx.users.unlock_title', { name: user.username }),
            description: t('settingsUx.users.unlock_desc'),
            confirmLabel: t('settingsUx.users.unlock'),
        }))) return;
        try {
            await usersApi.unlock(user.id);
            toast.success(t('settingsUx.users.unlocked', { name: user.username }));
            void refresh();
        } catch (err) {
            showApiError(err);
        }
    };

    const handleResetMfa = async (user: User) => {
        if (!(await confirmAction({
            title: t('settingsUx.users.reset_mfa_title', { name: user.username }),
            description: t('settingsUx.users.reset_mfa_desc'),
            confirmLabel: t('settingsUx.users.reset_mfa'),
            destructive: true,
        }))) return;
        try {
            await usersApi.resetMfa(user.id);
            toast.success(t('settingsUx.users.mfa_was_reset', { name: user.username }));
            void refresh();
        } catch (err) {
            showApiError(err);
        }
    };

    const scopeText = (user: User) => {
        const parts: string[] = [];
        if (user.site_ids?.length > 0) parts.push(t('usersPage.site_count', { count: user.site_ids.length }));
        if (user.area_ids?.length > 0) parts.push(t('usersPage.area_count', { count: user.area_ids.length }));
        return parts.join(', ') || t('usersPage.all_sites');
    };

    const actionsOf = (user: User): RowAction[] => [
        ...(isLocked(user) ? [{ id: 'unlock', label: t('settingsUx.users.unlock'), primary: true, onSelect: () => void handleUnlock(user) }] : []),
        { id: 'edit', label: t('common.edit'), onSelect: () => setEditor({ user }) },
        ...(user.role !== 'admin' ? [{ id: 'permissions', label: t('usersPage.manage_permissions'), onSelect: () => void openPermsDialog(user) }] : []),
        ...(user.mfa_enabled && user.id !== currentUser?.id ? [{ id: 'reset-mfa', label: t('settingsUx.users.reset_mfa'), onSelect: () => void handleResetMfa(user) }] : []),
        { id: 'delete', label: t('common.delete'), destructive: true, separatorBefore: true, disabled: user.id === currentUser?.id, onSelect: () => void handleDelete(user) },
    ];
    const create = <Button onClick={() => setEditor({ user: null })}><Plus size={16} aria-hidden /> {t('usersPage.add')}</Button>;

    return (
        <div className="space-y-6">
            <SettingsPageHeader
                title={t('usersPage.title')}
                description={t('usersPage.subtitle')}
                secondaryActions={<Button variant="outline" asChild><Link to="/settings/users/invites">{t('settingsUx.users.invite')}</Link></Button>}
                actions={create}
            />

            <QueryState isLoading={usersQuery.isLoading} error={usersQuery.error} onRetry={() => void usersQuery.refetch()}
                errorTitle={t('usersPage.load_failed')}>
                <div className="space-y-3">
                    <Toolbar>
                        <SearchInput value={search} onValueChange={setSearch} placeholder={showOrg ? t('settingsUx.users.search') : t('settingsUx.users.search_org')} className="sm:w-72" />
                        <Select value={roleFilter} onValueChange={(v) => setRoleFilter(v as RoleFilter)}>
                            <SelectTrigger className="w-44 max-sm:w-[calc(50%-0.25rem)]" aria-label={t('usersPage.role')}><SelectValue /></SelectTrigger>
                            <SelectContent>
                                <SelectItem value="all">{t('settingsUx.users.all_roles')}</SelectItem>
                                <SelectItem value="admin">{t('nav.admin_role')}</SelectItem>
                                <SelectItem value="user">{t('nav.user_role')}</SelectItem>
                                <SelectItem value="assessor">{t('asm.role_assessor')}</SelectItem>
                            </SelectContent>
                        </Select>
                        <Select value={statusFilter} onValueChange={(v) => setStatusFilter(v as StatusFilter)}>
                            <SelectTrigger className="w-44 max-sm:w-[calc(50%-0.25rem)]" aria-label={t('settingsUx.users.col_status')}><SelectValue /></SelectTrigger>
                            <SelectContent>
                                <SelectItem value="all">{t('settingsUx.users.all_states')}</SelectItem>
                                <SelectItem value="locked">{t('settingsUx.users.locked')}</SelectItem>
                                <SelectItem value="mfa_on">{t('settingsUx.users.mfa_on')}</SelectItem>
                                <SelectItem value="mfa_off">{t('settingsUx.users.mfa_off')}</SelectItem>
                            </SelectContent>
                        </Select>
                        <span className="text-sm text-muted-foreground sm:ml-auto">{t('settingsUx.users.count', { count: filtered.length })}</span>
                    </Toolbar>

                    <div className="overflow-hidden rounded-lg border bg-card">
                        {filtered.length === 0 ? (
                            filtering ? (
                                <EmptyState icon={Search} title={t('settingsUx.users.no_match')} description={t('settingsUx.users.no_match_desc')}
                                    action={<Button variant="outline" onClick={() => { setSearch(''); setRoleFilter('all'); setStatusFilter('all'); }}>{t('settingsUx.clear_filters')}</Button>} />
                            ) : (
                                <EmptyState icon={Users} title={t('settingsUx.users.empty_title')} description={t('settingsUx.users.empty_desc')} action={create} />
                            )
                        ) : (
                            <Table>
                                <TableHeader>
                                    <TableRow>
                                        <TableHead>{t('settingsUx.users.col_user')}</TableHead>
                                        <TableHead>{t('usersPage.role')}</TableHead>
                                        {showOrg && <TableHead>{t('common.organization')}</TableHead>}
                                        <TableHead>{t('usersPage.col_sees')}</TableHead>
                                        <TableHead>{t('settingsUx.users.col_status')}</TableHead>
                                        <TableHead className="hidden xl:table-cell">{t('settingsUx.users.col_last_login')}</TableHead>
                                        <TableHead className="w-0"><span className="sr-only">{t('common.actions')}</span></TableHead>
                                    </TableRow>
                                </TableHeader>
                                <TableBody>
                                    {pager.visible.map((user) => (
                                        <TableRow key={user.id}>
                                            <TableCell className="sm:whitespace-nowrap">
                                                <div className="flex items-center gap-2">
                                                    <button type="button" onClick={() => setEditor({ user })} aria-label={t('settingsUx.users.edit', { name: user.username })}
                                                        className="text-left font-medium underline-offset-4 hover:underline">
                                                        {user.full_name || user.username}
                                                    </button>
                                                    {user.id === currentUser?.id && <Badge variant="muted">{t('usersPage.you')}</Badge>}
                                                </div>
                                                <Second>{user.username}</Second>
                                            </TableCell>
                                            <TableCell>
                                                <p>{user.role === 'admin' ? t('nav.admin_role') : user.role === 'assessor' ? t('asm.role_assessor') : t('nav.user_role')}</p>
                                                {user.role !== 'admin' && <Second>{user.i3x_write ? t('usersPage.read_write') : t('usersPage.read_only')}</Second>}
                                            </TableCell>
                                            {showOrg && (
                                                <TableCell>
                                                    {user.org_id ? (user.org_name || t('usersPage.org_fallback', { id: user.org_id })) : t('usersPage.every_org')}
                                                </TableCell>
                                            )}
                                            <TableCell className="min-w-24">{user.org_id ? scopeText(user) : t('usersPage.all_sites')}</TableCell>
                                            <TableCell className="whitespace-nowrap">
                                                {isLocked(user)
                                                    ? <StatusBadge tone="critical">{t('settingsUx.users.locked_until', { time: new Date(user.locked_until as string).toLocaleTimeString(i18n.language, { hour: '2-digit', minute: '2-digit' }) })}</StatusBadge>
                                                    : <StatusBadge tone="good">{t('settingsUx.users.active')}</StatusBadge>}
                                                <Second>{user.mfa_enabled ? t('settingsUx.users.mfa_on') : t('settingsUx.users.no_mfa')}</Second>
                                            </TableCell>
                                            <TableCell className="hidden whitespace-nowrap xl:table-cell">
                                                {user.last_login_at
                                                    ? new Date(user.last_login_at).toLocaleString(i18n.language, { dateStyle: 'short', timeStyle: 'short' })
                                                    : <span className="text-muted-foreground">{t('settingsUx.users.never')}</span>}
                                            </TableCell>
                                            <TableCell>
                                                <RowActions label={user.full_name || user.username} actions={actionsOf(user)} />
                                            </TableCell>
                                        </TableRow>
                                    ))}
                                </TableBody>
                            </Table>
                        )}
                    </div>
                    <DataTablePagination page={pager.page} pages={pager.pages} setPage={pager.setPage} total={pager.total} pageSize={pager.pageSize} />
                </div>
            </QueryState>

            {editor && <UserDialog key={editor.user?.id ?? 'new'} user={editor.user} onClose={() => setEditor(null)} onSaved={() => void refresh()} />}
            {permsOf && <PermissionsDialog key={permsOf.user.id} user={permsOf.user} loaded={permsOf.loaded} onClose={() => setPermsOf(null)} />}
        </div>
    );
};

export default UsersPage;
