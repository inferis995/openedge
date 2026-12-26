import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { useNavigate } from 'react-router-dom';
import { PackageSearch, Pencil, Plus, QrCode, Search, Trash2 } from '@/components/icons';
import { articlesApi, type Article } from '@/api/articles';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { MoreActions } from '@/components/ui/more-actions';
import { Switch } from '@/components/ui/switch';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { PageHeader } from '@/components/ui/page-header';
import { QueryState } from '@/components/ui/page-state';
import { RowActions } from '@/components/table/RowActions';
import { Field } from '@/components/mes/common';
import { ColumnVisibilityMenu, DataTablePagination, DataTableToolbar } from '@/components/ui/data-table';
import { CustomFieldsForm } from '@/components/custom-fields/CustomFieldsForm';
import { CustomFieldValue } from '@/components/custom-fields/CustomFieldValue';
import { ActiveCustomFilters, CustomFilterMenu, CustomSortHead } from '@/components/custom-fields/CustomListTools';
import { CustomCsvButtons } from '@/components/custom-fields/CustomCsvButtons';
import { useCustomForm } from '@/components/custom-fields/useCustomForm';
import { useCustomList } from '@/components/custom-fields/useCustomList';
import { useColumnVisibility, usePagination } from '@/hooks/useDataTable';
import { useAuthStore } from '@/stores/useAuthStore';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import Gs1LabelDialog from '@/components/gs1/Gs1LabelDialog';
import Gs1SettingsDialog from '@/components/gs1/Gs1SettingsDialog';

/**
 * Articoli: the item master. Code, name, unit; what a company keeps on an
 * article beyond that — the customer, the drawing, the material, the shelf
 * life — are its custom fields, as columns, filters and in the dialog.
 */
export default function ArticlesPage() {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { isAdmin } = useAuthStore();
    const [text, setText] = useState('');
    const list = useCustomList('article');
    const { data: rows = [], isLoading, error, refetch } = useQuery({
        queryKey: ['articles', text, list.query],
        queryFn: () => articlesApi.list(text, list.query),
    });
    const cols = useColumnVisibility('articles', [
        { id: 'code', label: t('articles.code'), locked: true }, { id: 'name', label: t('articles.name') },
        { id: 'uom', label: t('articles.uom') }, { id: 'gtin', label: t('gs1.gtin') }, { id: 'active', label: t('articles.active') }, ...list.columns,
    ]);
    const page = usePagination(rows, 25);
    const [editing, setEditing] = useState<Article | 'new' | null>(null);
    const [labelOf, setLabelOf] = useState<Article | null>(null);
    const [gs1Settings, setGs1Settings] = useState(false);
    const del = useMutation({
        mutationFn: (id: number) => articlesApi.remove(id),
        onSuccess: () => { void qc.invalidateQueries({ queryKey: ['articles'] }); showApiSuccess(t('articles.deleted')); },
        onError: (e) => showApiError(e),
    });
    const filtered = !!text || list.active;
    const navigate = useNavigate();
    const remove = async (a: Article) => { if (await confirmAction({ title: t('articles.delete_confirm', { code: a.code }), destructive: true })) del.mutate(a.id); };
    return (
        <div className="space-y-6">
            <PageHeader title={t('articles.title')} description={t('articles.subtitle')}
                actions={isAdmin() ? <>
                    {(rows.length > 0 || filtered) && <Button onClick={() => setEditing('new')}><Plus className="size-4" aria-hidden /> {t('articles.new')}</Button>}
                    <MoreActions actions={[
                        { id: 'gs1', label: t('gs1.settings'), onSelect: () => setGs1Settings(true) },
                        { id: 'fields', label: t('customFields.manage'), onSelect: () => navigate('/settings/modules/custom-fields?entity=article') },
                    ]} />
                </> : undefined} />
            <div className="space-y-3">
            <DataTableToolbar search={text} onSearch={setText} searchPlaceholder={t('articles.search')}
                filters={<CustomFilterMenu list={list} />}
                actions={<>
                    <CustomCsvButtons entity="article" query={list.query} canImport={isAdmin()} onImported={() => void refetch()} />
                    <ColumnVisibilityMenu {...cols} />
                </>} />
            <ActiveCustomFilters list={list} />
            <QueryState isLoading={isLoading} error={error} onRetry={() => void refetch()} errorTitle={t('articles.load_failed')}>
                {rows.length === 0 ? (
                    filtered ? <EmptyState className="rounded-lg border bg-card" icon={Search} title={t('articles.no_match')} description={t('articles.no_match_hint')} />
                        : <EmptyState className="rounded-lg border bg-card" icon={PackageSearch} title={t('articles.empty')} description={t('articles.empty_hint')}
                            action={isAdmin() ? <Button onClick={() => setEditing('new')}><Plus className="size-4" aria-hidden /> {t('articles.new')}</Button> : undefined} />
                ) : (
                    <div>
                        <div className="overflow-hidden rounded-lg border bg-card max-sm:overflow-visible max-sm:border-0 max-sm:bg-transparent">
                            <Table>
                                <TableHeader>
                                    <TableRow>
                                        <TableHead>{t('articles.code')}</TableHead>
                                        {cols.isVisible('name') && <TableHead>{t('articles.name')}</TableHead>}
                                        {cols.isVisible('uom') && <TableHead>{t('articles.uom')}</TableHead>}
                                        {cols.isVisible('gtin') && <TableHead>{t('gs1.gtin')}</TableHead>}
                                        {cols.isVisible('active') && <TableHead>{t('articles.active')}</TableHead>}
                                        {list.defs.filter((d) => cols.isVisible(`cf.${d.key}`)).map((d) => <CustomSortHead key={d.key} d={d} list={list} />)}
                                        <TableHead className="w-28"><span className="sr-only">{t('common.actions')}</span></TableHead>
                                    </TableRow>
                                </TableHeader>
                                <TableBody>
                                    {page.visible.map((a) => (
                                        <TableRow key={a.id}>
                                            <TableCell className="font-medium">{a.code}</TableCell>
                                            {cols.isVisible('name') && <TableCell>{a.name}</TableCell>}
                                            {cols.isVisible('uom') && <TableCell>{a.uom}</TableCell>}
                                            {cols.isVisible('gtin') && <TableCell>{a.gtin ? <span className="font-mono text-xs">{a.gtin}</span> : <span className="text-muted-foreground">–</span>}</TableCell>}
                                            {cols.isVisible('active') && <TableCell>{a.active ? t('articles.in_use') : <span className="text-muted-foreground">{t('articles.not_in_use')}</span>}</TableCell>}
                                            {list.defs.filter((d) => cols.isVisible(`cf.${d.key}`)).map((d) => (
                                                <TableCell key={d.key}><CustomFieldValue def={d} value={a.custom?.[d.key]} lang={list.lang} /></TableCell>
                                            ))}
                                            <TableCell>
                                                {(isAdmin() || a.gtin) && <RowActions label={a.code} actions={[
                                                    ...(a.gtin ? [{ id: 'label', label: t('gs1.label'), icon: QrCode, onSelect: () => setLabelOf(a) }] : []),
                                                    ...(isAdmin() ? [
                                                        { id: 'edit', label: t('common.edit'), icon: Pencil, onSelect: () => setEditing(a) },
                                                        { id: 'delete', label: t('common.delete'), icon: Trash2, destructive: true, separatorBefore: true, onSelect: () => void remove(a) },
                                                    ] : []),
                                                ]} />}
                                            </TableCell>
                                        </TableRow>
                                    ))}
                                </TableBody>
                            </Table>
                        </div>
                        <DataTablePagination {...page} />
                    </div>
                )}
            </QueryState>
            </div>
            {editing && <ArticleDialog article={editing === 'new' ? null : editing} onClose={() => setEditing(null)} />}
            {labelOf && <Gs1LabelDialog target={{ kind: 'article', id: labelOf.id, code: labelOf.code }} onClose={() => setLabelOf(null)} />}
            {gs1Settings && <Gs1SettingsDialog onClose={() => setGs1Settings(false)} />}
        </div>
    );
}

function ArticleDialog({ article, onClose }: { article: Article | null; onClose: () => void }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [form, setForm] = useState({ code: article?.code ?? '', name: article?.name ?? '', description: article?.description ?? '', uom: article?.uom ?? 'pz', gtin: article?.gtin ?? '', active: article?.active ?? true });
    const cf = useCustomForm('article', { initial: article?.custom ?? null });
    const save = useMutation({
        mutationFn: () => {
            const body = { ...form, custom: cf.payload() };
            return article ? articlesApi.update(article.id, body) : articlesApi.create(body);
        },
        onSuccess: (a) => {
            void qc.invalidateQueries({ queryKey: ['articles'] });
            showApiSuccess(article ? t('articles.updated', { code: a.code }) : t('articles.created', { code: a.code }));
            onClose();
        },
        onError: (e) => { if (!cf.serverErrors(e)) showApiError(e, t('articles.save_failed')); },
    });
    return (
        <Dialog open onOpenChange={(v) => { if (!v) onClose(); }}>
            <DialogContent className="max-w-2xl">
                <DialogHeader>
                    <DialogTitle>{article ? t('articles.edit', { code: article.code }) : t('articles.new')}</DialogTitle>
                    <DialogDescription>{t('articles.dialog_desc')}</DialogDescription>
                </DialogHeader>
                <div className="grid gap-4 sm:grid-cols-2">
                    <Field label={t('articles.code')}><Input id="art-code" value={form.code} maxLength={80} onChange={(e) => setForm({ ...form, code: e.target.value })} /></Field>
                    <Field label={t('articles.name')}><Input id="art-name" value={form.name} maxLength={200} onChange={(e) => setForm({ ...form, name: e.target.value })} /></Field>
                    <Field label={t('articles.description')} className="sm:col-span-2"><Input id="art-desc" value={form.description} maxLength={2000} onChange={(e) => setForm({ ...form, description: e.target.value })} /></Field>
                    <Field label={t('gs1.gtin')} hint={t('gs1.gtin_hint')}>
                        <Input id="art-gtin" inputMode="numeric" value={form.gtin} maxLength={18} placeholder={t('gs1.gtin_placeholder')} onChange={(e) => setForm({ ...form, gtin: e.target.value })} />
                    </Field>
                    <Field label={t('articles.uom')}><Input id="art-uom" className="w-24" value={form.uom} maxLength={20} onChange={(e) => setForm({ ...form, uom: e.target.value })} /></Field>
                    <div className="flex min-h-9 items-center gap-3 sm:col-span-2">
                        <Switch id="art-active" checked={form.active} onCheckedChange={(v) => setForm({ ...form, active: v })} />
                        <Label htmlFor="art-active">{t('articles.in_use')}</Label>
                    </div>
                </div>
                {cf.has && (
                    <div className="border-t pt-4">
                        <CustomFieldsForm {...cf.formProps} idPrefix="art-cf" />
                    </div>
                )}
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                    <Button disabled={!form.code.trim() || save.isPending} onClick={() => { if (cf.validate()) save.mutate(); }}>{article ? t('common.save') : t('articles.create')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}
