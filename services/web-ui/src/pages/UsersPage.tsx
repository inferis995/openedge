import { useState, useEffect, useRef } from 'react';
import { useQuery } from '@tanstack/react-query';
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
    DialogHeader,
    DialogTitle,
    DialogFooter,
    DialogTrigger,
} from '@/components/ui/dialog';
import {
    Select,
    SelectContent,
    SelectItem,
    SelectTrigger,
    SelectValue,
} from '@/components/ui/select';
import { Users, Plus, Trash2, Pencil, Shield, User as UserIcon, Building2, Network, MapPin, Layers, KeyRound } from 'lucide-react';
import { Switch } from '@/components/ui/switch';
import { Site, Area } from '@/types';
import { confirmAction } from '@/lib/confirm';
import i18n from '@/i18n';
import { useTranslation } from 'react-i18next';
import apiClient from '@/api/client';
import { toast } from 'sonner';
import { showApiError } from '@/lib/api-error-handler';
import { startLoad } from '@/lib/startLoad';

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

const UsersPage = () => {
    const { t } = useTranslation();
    const [users, setUsers] = useState<User[]>([]);
    const [isLoading, setIsLoading] = useState(true);
    const [isCreateOpen, setIsCreateOpen] = useState(false);
    const [isEditOpen, setIsEditOpen] = useState(false);
    const [selectedUser, setSelectedUser] = useState<User | null>(null);
    const [error, setError] = useState<string | null>(null);

    const { organizations, isLoading: orgsLoading } = useOrganizations();

    // Form state — create
    const [newUsername, setNewUsername] = useState('');
    const [newPassword, setNewPassword] = useState('');
    const [newRole, setNewRole] = useState<'admin' | 'user'>('user');
    const [newFullName, setNewFullName] = useState('');
    const [newOrgId, setNewOrgId] = useState<number | null>(null);
    const [newI3xWrite, setNewI3xWrite] = useState(false);
    const [newSiteIds, setNewSiteIds] = useState<number[]>([]);
    const [newAreaIds, setNewAreaIds] = useState<number[]>([]);

    // Form state — edit
    const [editPassword, setEditPassword] = useState('');
    const [editRole, setEditRole] = useState<'admin' | 'user'>('user');
    const [editFullName, setEditFullName] = useState('');
    const [editOrgId, setEditOrgId] = useState<number | null>(null);
    const [editI3xWrite, setEditI3xWrite] = useState(false);
    const [editSiteIds, setEditSiteIds] = useState<number[]>([]);
    const [editAreaIds, setEditAreaIds] = useState<number[]>([]);

    const { user: currentUser, token } = useAuthStore();

    // RBAC permissions state
    const [isPermsOpen, setIsPermsOpen] = useState(false);
    const [permsUser, setPermsUser] = useState<User | null>(null);
    const [perms, setPerms] = useState({
        can_write_tags: false,
        can_ack_alarms: false,
        can_export_data: false,
        can_export_config: false,
        can_manage_recipes: false,
        can_manage_shifts: false,
        can_view_audit: false,
        can_download_installer: false,
        can_manage_reports: false,
    });
    const [permsSaving, setPermsSaving] = useState(false);

    const openPermsDialog = async (user: User) => {
        setPermsUser(user);
        try {
            const r = await fetch(`/api/users/${user.id}/permissions`, {
                headers: { Authorization: `Bearer ${token}` },
            });
            if (r.ok) {
                const data = await r.json();
                setPerms({
                    can_write_tags: data.can_write_tags ?? false,
                    can_ack_alarms: data.can_ack_alarms ?? false,
                    can_export_data: data.can_export_data ?? false,
                    can_export_config: (data as Record<string, boolean>).can_export_config ?? false,
                    can_manage_recipes: data.can_manage_recipes ?? false,
                    can_manage_shifts: data.can_manage_shifts ?? false,
                    can_view_audit: data.can_view_audit ?? false,
                    can_download_installer: data.can_download_installer ?? false,
                    can_manage_reports: (data as Record<string, boolean>).can_manage_reports ?? false,
                });
            }
        } catch { /* use defaults */ }
        setIsPermsOpen(true);
    };

    const savePerms = async () => {
        if (!permsUser) return;
        setPermsSaving(true);
        try {
            // fetch() does not throw on a 403 or a 500, and the error was
            // ignored anyway: the dialog closed as if the rights were saved.
            await apiClient.put(`/users/${permsUser.id}/permissions`, perms);
            toast.success(t('feedback.saved'));
            setIsPermsOpen(false);
        } catch (e) {
            showApiError(e);
        } finally {
            setPermsSaving(false);
        }
    };

    const fetchUsers = async () => {
        try {
            setIsLoading(true);
            const data = await usersApi.list();
            setUsers(data);
            setError(null);
        } catch (err) {
            setError(t('usersPage.load_failed'));
            console.error(err);
        } finally {
            setIsLoading(false);
        }
    };

    useEffect(() => {
        startLoad(fetchUsers);
        // eslint-disable-next-line react-hooks/exhaustive-deps -- mount-once load; fetchUsers is recreated per render by design
    }, []);

    const handleCreate = async () => {
        try {
            const req: CreateUserRequest = {
                username: newUsername,
                password: newPassword,
                role: newRole,
                full_name: newFullName,
                org_id: newOrgId,
                i3x_write: newRole === 'admin' ? true : newI3xWrite,
                site_ids: newSiteIds,
                area_ids: newAreaIds,
            };
            await usersApi.create(req);
            setIsCreateOpen(false);
            resetCreateForm();
            fetchUsers();
        } catch (err: unknown) {
            const error = err as { response?: { status?: number } };
            if (error.response?.status === 409) {
                setError(t('usersPage.username_exists'));
            } else {
                setError(t('usersPage.create_failed'));
            }
            console.error(err);
        }
    };

    const handleUpdate = async () => {
        if (!selectedUser) return;
        try {
            const req: UpdateUserRequest = {
                role: editRole,
                full_name: editFullName,
                org_id: editOrgId,
                i3x_write: editRole === 'admin' ? true : editI3xWrite,
                site_ids: editSiteIds,
                area_ids: editAreaIds,
            };
            if (editPassword) {
                req.password = editPassword;
            }
            await usersApi.update(selectedUser.id, req);
            setIsEditOpen(false);
            setSelectedUser(null);
            fetchUsers();
        } catch (err) {
            setError(t('usersPage.update_failed'));
            console.error(err);
        }
    };

    const handleDelete = async (user: User) => {
        if (user.id === currentUser?.id) {
            setError(t('usersPage.cannot_delete_self'));
            return;
        }
        if (await confirmAction({ title: i18n.t('ask.delete_user', { name: user.username }), description: i18n.t('ask.delete_user_desc'), destructive: true })) {
            try {
                await usersApi.delete(user.id);
                fetchUsers();
            } catch (err: unknown) {
                const error = err as { response?: { data?: { error?: string } } };
                setError(error.response?.data?.error || t('usersPage.delete_failed'));
                console.error(err);
            }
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

    const resetCreateForm = () => {
        setNewUsername('');
        setNewPassword('');
        setNewRole('user');
        setNewFullName('');
        setNewOrgId(null);
        setNewI3xWrite(false);
        setNewSiteIds([]);
        setNewAreaIds([]);
    };

    const scopeBadge = (user: User) => {
        if (!user.org_id) return null;
        const hasSiteScope = user.site_ids?.length > 0;
        const hasAreaScope = user.area_ids?.length > 0;
        if (!hasSiteScope && !hasAreaScope) return null;
        const parts: string[] = [];
        if (hasSiteScope) parts.push(t('usersPage.site_count', { count: user.site_ids.length }));
        if (hasAreaScope) parts.push(t('usersPage.area_count', { count: user.area_ids.length }));
        return (
            <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded text-xs font-medium bg-orange-100 text-orange-700 ml-1">
                <MapPin size={10} />
                {parts.join(' · ')}
            </span>
        );
    };

    if (isLoading) {
        return <div className="p-8 text-center text-slate-500">{t('usersPage.loading')}</div>;
    }

    return (
        <div className="space-y-6">
            <div className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
                <div>
                    <h2 className="text-2xl font-semibold tracking-tight">{t('usersPage.title')}</h2>
                    <p className="text-muted-foreground">
                        {t('usersPage.subtitle')}
                    </p>
                </div>
                <Dialog open={isCreateOpen} onOpenChange={setIsCreateOpen}>
                    <DialogTrigger asChild>
                        <Button className="gap-2">
                            <Plus size={16} /> {t('usersPage.add')}
                        </Button>
                    </DialogTrigger>
                    <DialogContent className="max-w-lg">
                        <DialogHeader>
                            <DialogTitle>{t('usersPage.create_title')}</DialogTitle>
                        </DialogHeader>
                        <div className="grid gap-4 py-4">
                            <div className="grid gap-1.5 sm:grid-cols-[9rem_minmax(0,1fr)] sm:items-center sm:gap-4">
                                <Label htmlFor="username" className="sm:text-right">{t('usersPage.username')}</Label>
                                <Input
                                    id="username"
                                    value={newUsername}
                                    onChange={(e) => setNewUsername(e.target.value)}
                                    className="w-full"
                                    placeholder={t('usersPage.username_placeholder')}
                                />
                            </div>
                            <div className="grid gap-1.5 sm:grid-cols-[9rem_minmax(0,1fr)] sm:items-center sm:gap-4">
                                <Label htmlFor="password" className="sm:text-right">{t('usersPage.password')}</Label>
                                <Input
                                    id="password"
                                    type="password"
                                    value={newPassword}
                                    onChange={(e) => setNewPassword(e.target.value)}
                                    className="w-full"
                                    placeholder={t('usersPage.password_placeholder')}
                                />
                            </div>
                            <div className="grid gap-1.5 sm:grid-cols-[9rem_minmax(0,1fr)] sm:items-center sm:gap-4">
                                <Label htmlFor="role" className="sm:text-right">{t('usersPage.role')}</Label>
                                <Select value={newRole} onValueChange={(v) => setNewRole(v as 'admin' | 'user')}>
                                    <SelectTrigger className="w-full">
                                        <SelectValue placeholder={t('usersPage.select_role')} />
                                    </SelectTrigger>
                                    <SelectContent>
                                        <SelectItem value="user">{t('usersPage.role_user_option')}</SelectItem>
                                        <SelectItem value="admin">{t('usersPage.role_admin_option')}</SelectItem>
                                    </SelectContent>
                                </Select>
                            </div>
                            <div className="grid gap-1.5 sm:grid-cols-[9rem_minmax(0,1fr)] sm:items-center sm:gap-4">
                                <Label htmlFor="fullname" className="sm:text-right">{t('usersPage.full_name')}</Label>
                                <Input
                                    id="fullname"
                                    value={newFullName}
                                    onChange={(e) => setNewFullName(e.target.value)}
                                    className="w-full"
                                    placeholder={t('usersPage.full_name_placeholder')}
                                />
                            </div>
                            <div className="grid gap-1.5 sm:grid-cols-[9rem_minmax(0,1fr)] sm:items-center sm:gap-4">
                                <Label htmlFor="org" className="sm:text-right">{t('common.organization')}</Label>
                                <Select
                                    value={newOrgId?.toString() || 'global'}
                                    onValueChange={(v) => setNewOrgId(v === 'global' ? null : parseInt(v))}
                                >
                                    <SelectTrigger className="w-full">
                                        <SelectValue placeholder={t('common.select_organization')} />
                                    </SelectTrigger>
                                    <SelectContent>
                                        <SelectItem value="global">{t('usersPage.global_admin_option')}</SelectItem>
                                        {!orgsLoading && organizations.map((org) => (
                                            <SelectItem key={org.id} value={org.id.toString()}>
                                                {org.name}
                                            </SelectItem>
                                        ))}
                                    </SelectContent>
                                </Select>
                            </div>

                            {/* Site / Area scope — only for org-scoped users */}
                            {newOrgId && (
                                <ScopeSelector
                                    orgId={newOrgId}
                                    selectedSiteIds={newSiteIds}
                                    selectedAreaIds={newAreaIds}
                                    onSiteIdsChange={setNewSiteIds}
                                    onAreaIdsChange={setNewAreaIds}
                                />
                            )}

                            {newRole !== 'admin' && (
                                <div className="grid gap-1.5 sm:grid-cols-[9rem_minmax(0,1fr)] sm:items-center sm:gap-4">
                                    <Label className="flex items-center gap-1 sm:justify-end sm:text-right">
                                        <Network size={13} className="text-muted-foreground" />
                                        {t('usersPage.write_permission')}
                                    </Label>
                                    <div className="flex items-center gap-3">
                                        <Switch
                                            checked={newI3xWrite}
                                            onCheckedChange={setNewI3xWrite}
                                        />
                                        <span className="text-sm text-muted-foreground">
                                            {newI3xWrite ? t('usersPage.read_write') : t('usersPage.read_only')}
                                        </span>
                                    </div>
                                </div>
                            )}
                        </div>
                        <DialogFooter>
                            <Button variant="outline" onClick={() => setIsCreateOpen(false)}>{t('common.cancel')}</Button>
                            <Button onClick={handleCreate} disabled={!newUsername || !newPassword || newPassword.length < 12}>
                                {t('common.create')}
                            </Button>
                        </DialogFooter>
                    </DialogContent>
                </Dialog>
            </div>

            {error && (
                <div className="p-4 rounded-md bg-red-50 text-red-700 border border-red-200">
                    {error}
                    <button className="ml-2 underline" onClick={() => setError(null)}>{t('usersPage.dismiss')}</button>
                </div>
            )}

            <div className="rounded-md border border-border bg-card">
                <Table>
                    <TableHeader>
                        <TableRow>
                            <TableHead className="w-[80px]">ID</TableHead>
                            <TableHead>{t('usersPage.username')}</TableHead>
                            <TableHead>{t('usersPage.full_name')}</TableHead>
                            <TableHead>{t('usersPage.role')}</TableHead>
                            <TableHead>{t('common.organization')}</TableHead>
                            <TableHead>{t('usersPage.col_access')}</TableHead>
                            <TableHead>{t('common.created_at')}</TableHead>
                            <TableHead className="text-right">{t('common.actions')}</TableHead>
                        </TableRow>
                    </TableHeader>
                    <TableBody>
                        {users.length === 0 ? (
                            <TableRow>
                                <TableCell colSpan={8} className="h-24 text-center">
                                    {t('usersPage.empty')}
                                </TableCell>
                            </TableRow>
                        ) : (
                            users.map((user) => (
                                <TableRow key={user.id}>
                                    <TableCell className="font-medium">{user.id}</TableCell>
                                    <TableCell className="flex items-center gap-2">
                                        <Users size={16} className="text-slate-500" />
                                        <span className="font-semibold">{user.username}</span>
                                        {user.id === currentUser?.id && (
                                            <span className="text-xs bg-blue-100 text-blue-700 px-2 py-0.5 rounded">{t('usersPage.you')}</span>
                                        )}
                                    </TableCell>
                                    <TableCell>{user.full_name || '-'}</TableCell>
                                    <TableCell>
                                        <span className={`inline-flex items-center gap-1 px-2 py-1 rounded text-xs font-medium ${user.role === 'admin'
                                            ? 'bg-purple-100 text-purple-700'
                                            : 'bg-slate-100 text-slate-700'
                                            }`}>
                                            {user.role === 'admin' ? <Shield size={12} /> : <UserIcon size={12} />}
                                            {user.role === 'admin' ? t('nav.admin_role') : t('nav.user_role')}
                                        </span>
                                    </TableCell>
                                    <TableCell>
                                        {user.org_id ? (
                                            <div className="flex flex-wrap items-center gap-1">
                                                <span className="inline-flex items-center gap-1 px-2 py-1 rounded text-xs font-medium bg-green-100 text-green-700">
                                                    <Building2 size={12} />
                                                    {user.org_name || t('usersPage.org_fallback', { id: user.org_id })}
                                                </span>
                                                {scopeBadge(user)}
                                            </div>
                                        ) : (
                                            <span className="inline-flex items-center gap-1 px-2 py-1 rounded text-xs font-medium bg-gray-100 text-gray-600">
                                                <Building2 size={12} />
                                                {t('usersPage.global_admin')}
                                            </span>
                                        )}
                                    </TableCell>
                                    <TableCell>
                                        {user.role === 'admin' ? (
                                            <span className="inline-flex items-center gap-1 px-2 py-1 rounded text-xs font-medium bg-purple-100 text-purple-700">
                                                <Network size={11} /> {t('usersPage.access_admin')}
                                            </span>
                                        ) : user.i3x_write ? (
                                            <span className="inline-flex items-center gap-1 px-2 py-1 rounded text-xs font-medium bg-blue-100 text-blue-700">
                                                <Network size={11} /> {t('usersPage.read_write')}
                                            </span>
                                        ) : (
                                            <span className="inline-flex items-center gap-1 px-2 py-1 rounded text-xs font-medium bg-gray-100 text-gray-500">
                                                <Network size={11} /> {t('usersPage.read_only')}
                                            </span>
                                        )}
                                    </TableCell>
                                    <TableCell>{new Date(user.created_at).toLocaleDateString(i18n.language)}</TableCell>
                                    <TableCell className="text-right">
                                        <div className="flex items-center justify-end gap-2">
                                            {user.role !== 'admin' && (
                                                <Button
                                                    variant="ghost"
                                                    size="icon"
                                                    className="h-10 sm:h-8 w-10 sm:w-8 text-amber-500 hover:text-amber-700"
                                                    onClick={() => openPermsDialog(user)}
                                                    title={t('usersPage.manage_permissions')}
                                                >
                                                    <KeyRound size={16} />
                                                </Button>
                                            )}
                                            <Button
                                                variant="ghost"
                                                size="icon"
                                                className="h-10 sm:h-8 w-10 sm:w-8 text-slate-500 hover:text-slate-700"
                                                onClick={() => openEditDialog(user)}
                                            >
                                                <Pencil size={16} />
                                            </Button>
                                            <Button
                                                variant="ghost"
                                                size="icon"
                                                className="h-10 sm:h-8 w-10 sm:w-8 text-red-500 hover:text-red-600 hover:bg-red-50"
                                                onClick={() => handleDelete(user)}
                                                disabled={user.id === currentUser?.id}
                                            >
                                                <Trash2 size={16} />
                                            </Button>
                                        </div>
                                    </TableCell>
                                </TableRow>
                            ))
                        )}
                    </TableBody>
                </Table>
            </div>

            {/* Permissions Dialog */}
            <Dialog open={isPermsOpen} onOpenChange={setIsPermsOpen}>
                <DialogContent className="max-w-md">
                    <DialogHeader>
                        <DialogTitle>{t('usersPage.perms_title', { name: permsUser?.username })}</DialogTitle>
                    </DialogHeader>
                    <div className="space-y-3 py-2">
                        {([
                            // The label said "(i3x)" back when that API was the
                            // only thing checking it. It now governs every way
                            // of commanding an output — synoptic buttons, the
                            // tag write endpoint and recipe loads — so calling
                            // it an integration setting would understate it
                            // badly to whoever is ticking the box.
                            ['can_write_tags', 'usersPage.perm.can_write_tags'],
                            ['can_ack_alarms', 'usersPage.perm.can_ack_alarms'],
                            ['can_export_data', 'usersPage.perm.can_export_data'],
                            ['can_export_config', 'usersPage.perm.can_export_config'],
                            ['can_manage_recipes', 'usersPage.perm.can_manage_recipes'],
                            ['can_manage_shifts', 'usersPage.perm.can_manage_shifts'],
                            ['can_view_audit', 'usersPage.perm.can_view_audit'],
                            ['can_download_installer', 'usersPage.perm.can_download_installer'],
                            ['can_manage_reports', 'usersPage.perm.can_manage_reports'],
                        ] as [keyof typeof perms, string][]).map(([key, label]) => (
                            <label key={key} className="flex items-center justify-between cursor-pointer select-none">
                                <span className="text-sm">{t(label)}</span>
                                <Switch
                                    checked={perms[key]}
                                    onCheckedChange={(v) => setPerms(p => ({ ...p, [key]: v }))}
                                />
                            </label>
                        ))}
                    </div>
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setIsPermsOpen(false)}>{t('common.cancel')}</Button>
                        <Button onClick={savePerms} disabled={permsSaving}>
                            {permsSaving ? t('usersPage.saving') : t('usersPage.save_permissions')}
                        </Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>

            {/* Edit Dialog */}
            <Dialog open={isEditOpen} onOpenChange={setIsEditOpen}>
                <DialogContent className="max-w-lg">
                    <DialogHeader>
                        <DialogTitle>{t('usersPage.edit_title', { name: selectedUser?.username })}</DialogTitle>
                    </DialogHeader>
                    <div className="grid gap-4 py-4">
                        <div className="grid gap-1.5 sm:grid-cols-[9rem_minmax(0,1fr)] sm:items-center sm:gap-4">
                            <Label htmlFor="edit-password" className="sm:text-right">{t('usersPage.new_password')}</Label>
                            <Input
                                id="edit-password"
                                type="password"
                                value={editPassword}
                                onChange={(e) => setEditPassword(e.target.value)}
                                className="w-full"
                                placeholder={t('usersPage.new_password_placeholder')}
                            />
                        </div>
                        <div className="grid gap-1.5 sm:grid-cols-[9rem_minmax(0,1fr)] sm:items-center sm:gap-4">
                            <Label htmlFor="edit-role" className="sm:text-right">{t('usersPage.role')}</Label>
                            <Select value={editRole} onValueChange={(v) => setEditRole(v as 'admin' | 'user')}>
                                <SelectTrigger className="w-full">
                                    <SelectValue placeholder={t('usersPage.select_role')} />
                                </SelectTrigger>
                                <SelectContent>
                                    <SelectItem value="user">{t('usersPage.role_user_option')}</SelectItem>
                                    <SelectItem value="admin">{t('usersPage.role_admin_option')}</SelectItem>
                                </SelectContent>
            </Select>
                        </div>
                        <div className="grid gap-1.5 sm:grid-cols-[9rem_minmax(0,1fr)] sm:items-center sm:gap-4">
                            <Label htmlFor="edit-fullname" className="sm:text-right">{t('usersPage.full_name')}</Label>
                            <Input
                                id="edit-fullname"
                                value={editFullName}
                                onChange={(e) => setEditFullName(e.target.value)}
                                className="w-full"
                            />
                        </div>
                        <div className="grid gap-1.5 sm:grid-cols-[9rem_minmax(0,1fr)] sm:items-center sm:gap-4">
                            <Label htmlFor="edit-org" className="sm:text-right">{t('common.organization')}</Label>
                            <Select
                                value={editOrgId?.toString() || 'global'}
                                onValueChange={(v) => setEditOrgId(v === 'global' ? null : parseInt(v))}
                            >
                                <SelectTrigger className="w-full">
                                    <SelectValue placeholder={t('common.select_organization')} />
                                </SelectTrigger>
                                <SelectContent>
                                    <SelectItem value="global">{t('usersPage.global_admin_option')}</SelectItem>
                                    {!orgsLoading && organizations.map((org) => (
                                        <SelectItem key={org.id} value={org.id.toString()}>
                                            {org.name}
                                        </SelectItem>
                                    ))}
                                </SelectContent>
                            </Select>
                        </div>

                        {/* Site / Area scope */}
                        {editOrgId && (
                            <ScopeSelector
                                orgId={editOrgId}
                                selectedSiteIds={editSiteIds}
                                selectedAreaIds={editAreaIds}
                                onSiteIdsChange={setEditSiteIds}
                                onAreaIdsChange={setEditAreaIds}
                            />
                        )}

                        {editRole !== 'admin' && (
                            <div className="grid gap-1.5 sm:grid-cols-[9rem_minmax(0,1fr)] sm:items-center sm:gap-4">
                                <Label className="flex items-center gap-1 sm:justify-end sm:text-right">
                                    <Network size={13} className="text-muted-foreground" />
                                    {t('usersPage.write_permission')}
                                </Label>
                                <div className="flex items-center gap-3">
                                    <Switch
                                        checked={editI3xWrite}
                                        onCheckedChange={setEditI3xWrite}
                                    />
                                    <span className="text-sm text-muted-foreground">
                                        {editI3xWrite ? t('usersPage.read_write') : t('usersPage.read_only')}
                                    </span>
                                </div>
                            </div>
                        )}
                    </div>
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setIsEditOpen(false)}>{t('common.cancel')}</Button>
                        <Button onClick={handleUpdate}>{t('usersPage.save_changes')}</Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </div>
    );
};

export default UsersPage;
