import { useState, useEffect, useMemo, useRef, type ReactNode } from 'react';
import { Link } from 'react-router-dom';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { usersApi, User, CreateUserRequest, UpdateUserRequest } from '@/api/users';
import { sitesApi } from '@/api/sites';
import { areasApi } from '@/api/areas';
import { useAuthStore } from '@/stores/useAuthStore';
import { useOrganizations } from '@/hooks/useOrganizations';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Checkbox } from '@/components/ui/checkbox';
import {
    Table,
    TableBody,
    TableCell,
    TableHead,
    TableHeader,
    TableRow,
} from '@/components/ui/table';
import {
    Dialog,
    DialogContent,
    DialogDescription,
    DialogHeader,
    DialogTitle,
    DialogFooter,
} from '@/components/ui/dialog';
import {
    Select,
    SelectContent,
    SelectItem,
    SelectTrigger,
    SelectValue,
} from '@/components/ui/select';
import {
    Users, Plus, Trash2, Pencil, Shield, ShieldCheck, ShieldOff, User as UserIcon, Building2, Network, MapPin, Layers, KeyRound,
    Lock, LockOpen, Search, UserPlus,
} from 'lucide-react';
import { Switch } from '@/components/ui/switch';
import { Site, Area } from '@/types';
import { confirmAction } from '@/lib/confirm';
import i18n from '@/i18n';
import { useTranslation } from 'react-i18next';
import apiClient from '@/api/client';
import { toast } from 'sonner';
import { showApiError } from '@/lib/api-error-handler';
import { QueryState } from '@/components/ui/page-state';
import { EmptyState } from '@/components/ui/empty-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { DataTablePagination, DataTableToolbar } from '@/components/ui/data-table';
import { usePagination } from '@/hooks/useDataTable';
import { SettingsPageHeader } from '@/components/settings/SettingsPageHeader';

// ---------- scope selector sub-component ----------

interface ScopeSelectorProps {
    orgId: number | null;
    selectedSiteIds: number[];
    selectedAreaIds: number[];
    onSiteIdsChange: (ids: number[]) => void;
    onAreaIdsChange: (ids: number[]) => void;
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

    const allSites = selectedSiteIds.length === 0;
    const allAreas = selectedAreaIds.length === 0;

    return (
        <div className="space-y-3 border border-border rounded-md p-3 bg-muted/30">
            {/* Site scope */}
            <div>
                <div className="mb-2 flex flex-wrap items-center gap-x-2 gap-y-0.5">
                    <MapPin size={13} className="text-muted-foreground" />
                    <span className="text-sm font-medium">{t('usersPage.scope_sites')}</span>
                    {allSites && (
                        <span className="w-full text-xs text-muted-foreground sm:ml-auto sm:w-auto">{t('usersPage.scope_all_sites')}</span>
                    )}
                </div>
                {loadingSites ? (
                    <p className="text-xs text-muted-foreground">{t('usersPage.loading_sites')}</p>
                ) : sites.length === 0 ? (
                    <p className="text-xs text-muted-foreground">{t('usersPage.no_sites')}</p>
                ) : (
                    <div className="flex flex-wrap gap-x-4 gap-y-1">
                        {sites.map((site) => (
                            <label key={site.id} className="flex items-center gap-1.5 text-sm cursor-pointer">
                                <Checkbox
                                    checked={selectedSiteIds.includes(site.id)}
                                    onCheckedChange={(v) => toggleSite(site.id, !!v)}
                                />
                                {site.name}
                            </label>
                        ))}
                    </div>
                )}
            </div>

            {selectedSiteIds.length > 0 && <p className="text-xs text-muted-foreground">{t('plantScope.user_hint')}</p>}

            {/* Area scope — visible only when at least one site is selected */}
            {selectedSiteIds.length > 0 && (
                <div className="border-t border-border pt-3">
                    <div className="mb-2 flex flex-wrap items-center gap-x-2 gap-y-0.5">
                        <Layers size={13} className="text-muted-foreground" />
                        <span className="text-sm font-medium">{t('usersPage.scope_areas')}</span>
                        {allAreas && (
                            <span className="w-full text-xs text-muted-foreground sm:ml-auto sm:w-auto">{t('usersPage.scope_all_areas')}</span>
                        )}
                    </div>
                    {loadingAreas ? (
                        <p className="text-xs text-muted-foreground">{t('usersPage.loading_areas')}</p>
                    ) : areas.length === 0 ? (
                        <p className="text-xs text-muted-foreground">{t('usersPage.no_areas')}</p>
                    ) : (
                        <div className="flex flex-wrap gap-x-4 gap-y-1">
                            {areas.map((area) => (
                                <label key={area.id} className="flex items-center gap-1.5 text-sm cursor-pointer">
                                    <Checkbox
                                        checked={selectedAreaIds.includes(area.id)}
                                        onCheckedChange={(v) => toggleArea(area.id, !!v)}
                                    />
                                    {area.name}
                                </label>
                            ))}
                        </div>
                    )}
                </div>
            )}
        </div>
    );
};

// ---------- main page ----------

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
const NO_PERMS = Object.fromEntries(PERMISSIONS.map((p) => [p.key, false])) as Perms;
const PERM_GROUPS = ['plant', 'production', 'data', 'admin'] as const;

type RoleFilter = 'all' | 'admin' | 'user' | 'assessor';
type StatusFilter = 'all' | 'locked' | 'mfa_on' | 'mfa_off';

const isLocked = (u: User) => !!u.locked_until && new Date(u.locked_until).getTime() > Date.now();

function initials(u: User): string {
    const src = (u.full_name || u.username).trim();
    const parts = src.split(/\s+/).filter(Boolean);
    return ((parts[0]?.[0] ?? '') + (parts.length > 1 ? parts[parts.length - 1][0] : '')).toUpperCase() || '?';
}

/** The fields of the create and edit dialogs, with their messages under them. */
function FieldRow({ id, label, error, help, children }: { id?: string; label: string; error?: string; help?: string; children: ReactNode }) {
    return (
        <div className="grid gap-1.5">
            <Label htmlFor={id}>{label}</Label>
            {children}
            {error ? (
                <p id={id ? `${id}-error` : undefined} className="text-xs text-destructive" role="alert">{error}</p>
            ) : help ? <p className="text-xs text-muted-foreground">{help}</p> : null}
        </div>
    );
}

const UsersPage = () => {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { user: currentUser, isGlobalAdmin } = useAuthStore();
    const { organizations, isLoading: orgsLoading } = useOrganizations();

    const usersQuery = useQuery({ queryKey: ['users'], queryFn: usersApi.list });
    const users = useMemo(() => usersQuery.data ?? [], [usersQuery.data]);
    const refresh = () => qc.invalidateQueries({ queryKey: ['users'] });

    // Toolbar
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
    const showOrg = isGlobalAdmin();

    // Create
    const [isCreateOpen, setIsCreateOpen] = useState(false);
    const [createTried, setCreateTried] = useState(false);
    const [newUsername, setNewUsername] = useState('');
    const [newPassword, setNewPassword] = useState('');
    const [newRole, setNewRole] = useState<'admin' | 'user' | 'assessor'>('user');
    const [newFullName, setNewFullName] = useState('');
    const [newOrgId, setNewOrgId] = useState<number | null>(currentUser?.org_id ?? null);
    const [newI3xWrite, setNewI3xWrite] = useState(false);
    const [newSiteIds, setNewSiteIds] = useState<number[]>([]);
    const [newAreaIds, setNewAreaIds] = useState<number[]>([]);
    const [saving, setSaving] = useState(false);
    const createErrors = {
        username: newUsername.trim() === '' ? t('settingsUx.users.err_username') : undefined,
        password: newPassword.length < 12 ? t('settingsUx.users.err_password') : undefined,
    };

    // Edit
    const [isEditOpen, setIsEditOpen] = useState(false);
    const [selectedUser, setSelectedUser] = useState<User | null>(null);
    const [editPassword, setEditPassword] = useState('');
    const [editRole, setEditRole] = useState<'admin' | 'user' | 'assessor'>('user');
    const [editFullName, setEditFullName] = useState('');
    const [editOrgId, setEditOrgId] = useState<number | null>(null);
    const [editI3xWrite, setEditI3xWrite] = useState(false);
    const [editSiteIds, setEditSiteIds] = useState<number[]>([]);
    const [editAreaIds, setEditAreaIds] = useState<number[]>([]);
    const editPasswordError = editPassword !== '' && editPassword.length < 12 ? t('settingsUx.users.err_password') : undefined;

    // Permissions
    const [isPermsOpen, setIsPermsOpen] = useState(false);
    const [permsUser, setPermsUser] = useState<User | null>(null);
    const [perms, setPerms] = useState<Perms>(NO_PERMS);
    const [permsLoaded, setPermsLoaded] = useState<Perms>(NO_PERMS);
    const [permsSaving, setPermsSaving] = useState(false);
    const permsDirty = PERMISSIONS.some((p) => perms[p.key] !== permsLoaded[p.key]);

    const openPermsDialog = async (user: User) => {
        setPermsUser(user);
        let next: Perms;
        try {
            const r = await apiClient.get<Partial<Perms>>(`/users/${user.id}/permissions`);
            next = Object.fromEntries(PERMISSIONS.map((p) => [p.key, !!r.data?.[p.key]])) as Perms;
        } catch (e) {
            showApiError(e);
            return;
        }
        setPerms(next);
        setPermsLoaded(next);
        setIsPermsOpen(true);
    };

    const savePerms = async () => {
        if (!permsUser) return;
        setPermsSaving(true);
        try {
            await apiClient.put(`/users/${permsUser.id}/permissions`, perms);
            toast.success(t('settingsUx.users.perms_saved', { name: permsUser.username }));
            setIsPermsOpen(false);
        } catch (e) {
            showApiError(e);
        } finally {
            setPermsSaving(false);
        }
    };

    const resetCreateForm = () => {
        setCreateTried(false);
        setNewUsername('');
        setNewPassword('');
        setNewRole('user');
        setNewFullName('');
        setNewOrgId(currentUser?.org_id ?? null);
        setNewI3xWrite(false);
        setNewSiteIds([]);
        setNewAreaIds([]);
    };

    const handleCreate = async () => {
        setCreateTried(true);
        if (createErrors.username || createErrors.password) return;
        setSaving(true);
        try {
            const req: CreateUserRequest = {
                username: newUsername.trim(),
                password: newPassword,
                role: newRole,
                full_name: newFullName,
                org_id: newOrgId,
                i3x_write: newRole === 'admin' ? true : newI3xWrite,
                site_ids: newSiteIds,
                area_ids: newAreaIds,
            };
            await usersApi.create(req);
            toast.success(t('settingsUx.users.created', { name: req.username }));
            setIsCreateOpen(false);
            resetCreateForm();
            void refresh();
        } catch (err: unknown) {
            const error = err as { response?: { status?: number } };
            if (error.response?.status === 409) toast.error(t('usersPage.username_exists'));
            else showApiError(err);
        } finally {
            setSaving(false);
        }
    };

    const openEditDialog = (user: User) => {
        setSelectedUser(user);
        setEditRole(user.role);
        setEditFullName(user.full_name || '');
        setEditPassword('');
        setEditOrgId(user.org_id);
        setEditI3xWrite(user.i3x_write ?? false);
        setEditSiteIds(user.site_ids ?? []);
        setEditAreaIds(user.area_ids ?? []);
        setIsEditOpen(true);
    };

    const handleUpdate = async () => {
        if (!selectedUser || editPasswordError) return;
        setSaving(true);
        try {
            const req: UpdateUserRequest = {
                role: editRole,
                full_name: editFullName,
                org_id: editOrgId,
                i3x_write: editRole === 'admin' ? true : editI3xWrite,
                site_ids: editSiteIds,
                area_ids: editAreaIds,
            };
            if (editPassword) req.password = editPassword;
            await usersApi.update(selectedUser.id, req);
            toast.success(t('settingsUx.users.updated', { name: selectedUser.username }));
            setIsEditOpen(false);
            setSelectedUser(null);
            void refresh();
        } catch (err) {
            showApiError(err);
        } finally {
            setSaving(false);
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
        return parts.join(' · ');
    };

    const orgSelect = (id: string, value: number | null, onChange: (v: number | null) => void) => (
        <Select value={value?.toString() || 'global'} onValueChange={(v) => onChange(v === 'global' ? null : parseInt(v))}>
            <SelectTrigger id={id} className="w-full">
                <SelectValue placeholder={t('common.select_organization')} />
            </SelectTrigger>
            <SelectContent>
                {isGlobalAdmin() && <SelectItem value="global">{t('usersPage.global_admin_option')}</SelectItem>}
                {!orgsLoading && organizations.map((org) => (
                    <SelectItem key={org.id} value={org.id.toString()}>{org.name}</SelectItem>
                ))}
            </SelectContent>
        </Select>
    );

    const roleSelect = (id: string, value: 'admin' | 'user' | 'assessor', onChange: (v: 'admin' | 'user' | 'assessor') => void) => (
        <Select value={value} onValueChange={(v) => onChange(v as 'admin' | 'user' | 'assessor')}>
            <SelectTrigger id={id} className="w-full"><SelectValue placeholder={t('usersPage.select_role')} /></SelectTrigger>
            <SelectContent>
                <SelectItem value="user">{t('usersPage.role_user_option')}</SelectItem>
                <SelectItem value="admin">{t('usersPage.role_admin_option')}</SelectItem>
                {/* Runs OT security assessments where assigned (docs/modules/ASSESSMENT.md). */}
                <SelectItem value="assessor">{t('asm.role_assessor_option')}</SelectItem>
            </SelectContent>
        </Select>
    );

    const writeSwitch = (value: boolean, onChange: (v: boolean) => void) => (
        <div className="flex items-start gap-3 rounded-md border p-3">
            <Switch id="i3x-write" checked={value} onCheckedChange={onChange} />
            <div className="space-y-0.5">
                <Label htmlFor="i3x-write" className="flex items-center gap-1.5"><Network size={13} className="text-muted-foreground" />{t('usersPage.write_permission')}</Label>
                <p className="text-xs text-muted-foreground">{value ? t('usersPage.read_write') : t('usersPage.read_only')} — {t('settingsUx.users.write_help')}</p>
            </div>
        </div>
    );

    return (
        <div className="space-y-6">
            <SettingsPageHeader
                title={t('usersPage.title')}
                description={t('usersPage.subtitle')}
                secondaryActions={
                    <Button variant="outline" asChild className="gap-2">
                        <Link to="/settings/users/invites"><UserPlus size={16} aria-hidden /> {t('settingsUx.users.invite')}</Link>
                    </Button>
                }
                actions={
                    <Button className="gap-2" onClick={() => { resetCreateForm(); setIsCreateOpen(true); }}>
                        <Plus size={16} aria-hidden /> {t('usersPage.add')}
                    </Button>
                }
            />

            <QueryState isLoading={usersQuery.isLoading} error={usersQuery.error} onRetry={() => void usersQuery.refetch()}
                errorTitle={t('usersPage.load_failed')}>
                <div className="space-y-3">
                    <DataTableToolbar
                        search={search} onSearch={setSearch} searchPlaceholder={t('settingsUx.users.search')}
                        filters={<>
                            <Select value={roleFilter} onValueChange={(v) => setRoleFilter(v as RoleFilter)}>
                                <SelectTrigger className="h-9 w-40" aria-label={t('usersPage.role')}><SelectValue /></SelectTrigger>
                                <SelectContent>
                                    <SelectItem value="all">{t('settingsUx.users.all_roles')}</SelectItem>
                                    <SelectItem value="admin">{t('nav.admin_role')}</SelectItem>
                                    <SelectItem value="user">{t('nav.user_role')}</SelectItem>
                                    <SelectItem value="assessor">{t('asm.role_assessor')}</SelectItem>
                                </SelectContent>
                            </Select>
                            <Select value={statusFilter} onValueChange={(v) => setStatusFilter(v as StatusFilter)}>
                                <SelectTrigger className="h-9 w-48" aria-label={t('settingsUx.users.col_status')}><SelectValue /></SelectTrigger>
                                <SelectContent>
                                    <SelectItem value="all">{t('settingsUx.users.all_states')}</SelectItem>
                                    <SelectItem value="locked">{t('settingsUx.users.locked')}</SelectItem>
                                    <SelectItem value="mfa_on">{t('settingsUx.users.mfa_on')}</SelectItem>
                                    <SelectItem value="mfa_off">{t('settingsUx.users.mfa_off')}</SelectItem>
                                </SelectContent>
                            </Select>
                        </>}
                        actions={<span className="text-sm text-muted-foreground">{t('settingsUx.users.count', { count: filtered.length })}</span>}
                    />

                    <div className="rounded-lg border bg-card">
                        {filtered.length === 0 ? (
                            filtering ? (
                                <EmptyState icon={Search} title={t('settingsUx.users.no_match')} description={t('settingsUx.users.no_match_desc')}
                                    action={<Button variant="outline" size="sm" onClick={() => { setSearch(''); setRoleFilter('all'); setStatusFilter('all'); }}>{t('settingsUx.clear_filters')}</Button>} />
                            ) : (
                                <EmptyState icon={Users} title={t('settingsUx.users.empty_title')} description={t('settingsUx.users.empty_desc')}
                                    action={<Button size="sm" onClick={() => { resetCreateForm(); setIsCreateOpen(true); }}><Plus size={14} /> {t('usersPage.add')}</Button>} />
                            )
                        ) : (
                            <Table>
                                <TableHeader>
                                    <TableRow>
                                        <TableHead>{t('settingsUx.users.col_user')}</TableHead>
                                        <TableHead>{t('usersPage.role')}</TableHead>
                                        {showOrg && <TableHead className="hidden md:table-cell">{t('common.organization')}</TableHead>}
                                        <TableHead>{t('settingsUx.users.col_status')}</TableHead>
                                        <TableHead className="hidden 2xl:table-cell">{t('settingsUx.users.col_last_login')}</TableHead>
                                        <TableHead className="w-0 text-right"><span className="sr-only">{t('common.actions')}</span></TableHead>
                                    </TableRow>
                                </TableHeader>
                                <TableBody>
                                    {pager.visible.map((user) => {
                                        const locked = isLocked(user);
                                        const scope = scopeText(user);
                                        return (
                                            <TableRow key={user.id}>
                                                <TableCell>
                                                    <div className="flex items-center gap-3">
                                                        <span aria-hidden className="flex size-8 shrink-0 items-center justify-center rounded-full bg-muted text-xs font-semibold text-muted-foreground">{initials(user)}</span>
                                                        <div className="min-w-0">
                                                            <p className="flex items-center gap-1.5 truncate font-medium">
                                                                {user.full_name || user.username}
                                                                {user.id === currentUser?.id && <StatusBadge tone="info" dot={false}>{t('usersPage.you')}</StatusBadge>}
                                                            </p>
                                                            <p className="truncate font-mono text-xs text-muted-foreground">{user.username}</p>
                                                        </div>
                                                    </div>
                                                </TableCell>
                                                <TableCell>
                                                    <div className="space-y-1">
                                                        <StatusBadge tone={user.role === 'admin' ? 'info' : 'neutral'} dot={false}>
                                                            {user.role === 'admin' ? <Shield size={11} aria-hidden /> : <UserIcon size={11} aria-hidden />}
                                                            {user.role === 'admin' ? t('nav.admin_role') : user.role === 'assessor' ? t('asm.role_assessor') : t('nav.user_role')}
                                                        </StatusBadge>
                                                        {user.role !== 'admin' && (
                                                            <p className="text-xs text-muted-foreground">{user.i3x_write ? t('usersPage.read_write') : t('usersPage.read_only')}</p>
                                                        )}
                                                        {!showOrg && scope && <p className="flex items-center gap-1 text-xs text-muted-foreground"><MapPin size={11} aria-hidden />{scope}</p>}
                                                    </div>
                                                </TableCell>
                                                {showOrg && <TableCell className="hidden md:table-cell">
                                                    <p className="flex items-center gap-1.5 text-sm">
                                                        <Building2 size={13} className="shrink-0 text-muted-foreground" aria-hidden />
                                                        {user.org_id ? (user.org_name || t('usersPage.org_fallback', { id: user.org_id })) : t('usersPage.global_admin')}
                                                    </p>
                                                    {scope && <p className="flex items-center gap-1 text-xs text-muted-foreground"><MapPin size={11} aria-hidden />{scope}</p>}
                                                </TableCell>}
                                                <TableCell>
                                                    <div className="flex flex-wrap gap-1">
                                                        {locked
                                                            ? <StatusBadge tone="critical"><Lock size={11} aria-hidden />{t('settingsUx.users.locked')}</StatusBadge>
                                                            : <StatusBadge tone="good">{t('settingsUx.users.active')}</StatusBadge>}
                                                        {user.mfa_enabled
                                                            ? <StatusBadge tone="good" dot={false}><ShieldCheck size={11} aria-hidden />MFA</StatusBadge>
                                                            : <StatusBadge tone="neutral" dot={false}>{t('settingsUx.users.no_mfa')}</StatusBadge>}
                                                    </div>
                                                    {locked && user.locked_until && (
                                                        <p className="mt-1 text-xs text-muted-foreground">{t('settingsUx.users.locked_until', { time: new Date(user.locked_until).toLocaleTimeString(i18n.language, { hour: '2-digit', minute: '2-digit' }) })}</p>
                                                    )}
                                                </TableCell>
                                                <TableCell className="hidden text-sm text-muted-foreground 2xl:table-cell">
                                                    {user.last_login_at ? new Date(user.last_login_at).toLocaleString(i18n.language, { dateStyle: 'short', timeStyle: 'short' }) : t('settingsUx.users.never')}
                                                </TableCell>
                                                <TableCell className="text-right">
                                                    <div className="flex items-center justify-end gap-1">
                                                        {locked && (
                                                            <Button variant="ghost" size="icon" className="size-8 text-status-critical" onClick={() => void handleUnlock(user)}
                                                                aria-label={`${t('settingsUx.users.unlock')} ${user.username}`} title={t('settingsUx.users.unlock')}>
                                                                <LockOpen size={16} />
                                                            </Button>
                                                        )}
                                                        {user.mfa_enabled && user.id !== currentUser?.id && (
                                                            <Button variant="ghost" size="icon" className="size-8" onClick={() => void handleResetMfa(user)}
                                                                aria-label={`${t('settingsUx.users.reset_mfa')} ${user.username}`} title={t('settingsUx.users.reset_mfa')}>
                                                                <ShieldOff size={16} />
                                                            </Button>
                                                        )}
                                                        {user.role !== 'admin' && (
                                                            <Button variant="ghost" size="icon" className="size-8" onClick={() => void openPermsDialog(user)}
                                                                aria-label={t('usersPage.manage_permissions')} title={t('usersPage.manage_permissions')}>
                                                                <KeyRound size={16} />
                                                            </Button>
                                                        )}
                                                        <Button variant="ghost" size="icon" className="size-8" onClick={() => openEditDialog(user)}
                                                            aria-label={t('settingsUx.users.edit', { name: user.username })} title={t('common.edit')}>
                                                            <Pencil size={16} />
                                                        </Button>
                                                        <Button variant="ghost" size="icon" className="size-8 text-destructive hover:bg-destructive/10 hover:text-destructive"
                                                            onClick={() => void handleDelete(user)} disabled={user.id === currentUser?.id}
                                                            aria-label={t('settingsUx.users.delete', { name: user.username })} title={t('common.delete')}>
                                                            <Trash2 size={16} />
                                                        </Button>
                                                    </div>
                                                </TableCell>
                                            </TableRow>
                                        );
                                    })}
                                </TableBody>
                            </Table>
                        )}
                    </div>
                    <DataTablePagination page={pager.page} pages={pager.pages} setPage={pager.setPage} total={pager.total} pageSize={pager.pageSize} />
                </div>
            </QueryState>

            {/* Create */}
            <Dialog open={isCreateOpen} onOpenChange={setIsCreateOpen}>
                <DialogContent className="max-w-lg">
                    <DialogHeader>
                        <DialogTitle>{t('usersPage.create_title')}</DialogTitle>
                        <DialogDescription>{t('settingsUx.users.create_desc')}</DialogDescription>
                    </DialogHeader>
                    <form className="grid gap-4 py-2" noValidate onSubmit={(e) => { e.preventDefault(); void handleCreate(); }}>
                        <div className="grid gap-4 sm:grid-cols-2">
                            <FieldRow id="username" label={t('usersPage.username')} error={createTried ? createErrors.username : undefined}>
                                <Input id="username" value={newUsername} onChange={(e) => setNewUsername(e.target.value)} autoComplete="off"
                                    placeholder={t('usersPage.username_placeholder')} aria-invalid={createTried && !!createErrors.username} />
                            </FieldRow>
                            <FieldRow id="fullname" label={t('usersPage.full_name')}>
                                <Input id="fullname" value={newFullName} onChange={(e) => setNewFullName(e.target.value)} placeholder={t('usersPage.full_name_placeholder')} />
                            </FieldRow>
                        </div>
                        <FieldRow id="password" label={t('usersPage.password')} help={t('settingsUx.users.password_help')}
                            error={createTried || newPassword !== '' ? createErrors.password : undefined}>
                            <Input id="password" type="password" value={newPassword} onChange={(e) => setNewPassword(e.target.value)} autoComplete="new-password"
                                placeholder={t('usersPage.password_placeholder')} aria-invalid={!!createErrors.password && (createTried || newPassword !== '')} />
                        </FieldRow>
                        <div className="grid gap-4 sm:grid-cols-2">
                            <FieldRow id="role" label={t('usersPage.role')}>{roleSelect('role', newRole, setNewRole)}</FieldRow>
                            <FieldRow id="org" label={t('common.organization')}>{orgSelect('org', newOrgId, setNewOrgId)}</FieldRow>
                        </div>
                        {newOrgId && (
                            <ScopeSelector orgId={newOrgId} selectedSiteIds={newSiteIds} selectedAreaIds={newAreaIds}
                                onSiteIdsChange={setNewSiteIds} onAreaIdsChange={setNewAreaIds} />
                        )}
                        {newRole !== 'admin' && writeSwitch(newI3xWrite, setNewI3xWrite)}
                        <DialogFooter>
                            <Button type="button" variant="outline" onClick={() => setIsCreateOpen(false)}>{t('common.cancel')}</Button>
                            <Button type="submit" disabled={saving}>{t('common.create')}</Button>
                        </DialogFooter>
                    </form>
                </DialogContent>
            </Dialog>

            {/* Permissions */}
            <Dialog open={isPermsOpen} onOpenChange={setIsPermsOpen}>
                <DialogContent className="max-h-[90vh] max-w-xl overflow-y-auto">
                    <DialogHeader>
                        <DialogTitle>{t('usersPage.perms_title', { name: permsUser?.full_name || permsUser?.username })}</DialogTitle>
                        <DialogDescription>{t('settingsUx.users.perms_desc')}</DialogDescription>
                    </DialogHeader>
                    <div className="space-y-4 py-1">
                        {PERM_GROUPS.map((g) => (
                            <fieldset key={g} className="space-y-1">
                                <legend className="pb-1 text-xs font-medium text-muted-foreground">{t(`settingsUx.perm_group.${g}`)}</legend>
                                <div className="divide-y rounded-md border">
                                    {PERMISSIONS.filter((p) => p.group === g).map((p) => (
                                        <label key={p.key} htmlFor={`perm-${p.key}`} className="flex cursor-pointer items-start justify-between gap-4 p-3 hover:bg-muted/40">
                                            <span className="space-y-0.5">
                                                <span className="block text-sm font-medium">{t(`settingsUx.perm.${p.key}.title`)}</span>
                                                <span className="block text-xs text-muted-foreground">{t(`settingsUx.perm.${p.key}.desc`)}</span>
                                            </span>
                                            <Switch id={`perm-${p.key}`} checked={perms[p.key]}
                                                onCheckedChange={(v) => setPerms((prev) => ({ ...prev, [p.key]: v }))} />
                                        </label>
                                    ))}
                                </div>
                            </fieldset>
                        ))}
                    </div>
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setIsPermsOpen(false)}>{t('common.cancel')}</Button>
                        <Button onClick={() => void savePerms()} disabled={permsSaving || !permsDirty}>
                            {permsSaving ? t('usersPage.saving') : t('usersPage.save_permissions')}
                        </Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>

            {/* Edit */}
            <Dialog open={isEditOpen} onOpenChange={setIsEditOpen}>
                <DialogContent className="max-w-lg">
                    <DialogHeader>
                        <DialogTitle>{t('usersPage.edit_title', { name: selectedUser?.username })}</DialogTitle>
                    </DialogHeader>
                    <form className="grid gap-4 py-2" noValidate onSubmit={(e) => { e.preventDefault(); void handleUpdate(); }}>
                        <FieldRow id="edit-fullname" label={t('usersPage.full_name')}>
                            <Input id="edit-fullname" value={editFullName} onChange={(e) => setEditFullName(e.target.value)} />
                        </FieldRow>
                        <FieldRow id="edit-password" label={t('usersPage.new_password')} help={t('usersPage.new_password_placeholder')} error={editPasswordError}>
                            <Input id="edit-password" type="password" value={editPassword} onChange={(e) => setEditPassword(e.target.value)}
                                autoComplete="new-password" aria-invalid={!!editPasswordError} />
                        </FieldRow>
                        <div className="grid gap-4 sm:grid-cols-2">
                            <FieldRow id="edit-role" label={t('usersPage.role')}>{roleSelect('edit-role', editRole, setEditRole)}</FieldRow>
                            <FieldRow id="edit-org" label={t('common.organization')}>{orgSelect('edit-org', editOrgId, setEditOrgId)}</FieldRow>
                        </div>
                        {editOrgId && (
                            <ScopeSelector orgId={editOrgId} selectedSiteIds={editSiteIds} selectedAreaIds={editAreaIds}
                                onSiteIdsChange={setEditSiteIds} onAreaIdsChange={setEditAreaIds} />
                        )}
                        {editRole !== 'admin' && writeSwitch(editI3xWrite, setEditI3xWrite)}
                        <DialogFooter>
                            <Button type="button" variant="outline" onClick={() => setIsEditOpen(false)}>{t('common.cancel')}</Button>
                            <Button type="submit" disabled={saving || !!editPasswordError}>{t('usersPage.save_changes')}</Button>
                        </DialogFooter>
                    </form>
                </DialogContent>
            </Dialog>
        </div>
    );
};

export default UsersPage;
