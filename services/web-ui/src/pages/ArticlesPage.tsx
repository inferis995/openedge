import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router-dom';
import { Barcode, PackageSearch, Pencil, Plus, QrCode, Search, SlidersHorizontal, Trash2 } from '@/components/icons';
import { articlesApi, type Article } from '@/api/articles';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Switch } from '@/components/ui/switch';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { PageHeader } from '@/components/ui/page-header';
import { QueryState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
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
    return (
        <div className="space-y-6">
            <PageHeader title={t('articles.title')} icon={PackageSearch} description={t('articles.subtitle')}
                secondaryActions={isAdmin() ? <>
                    <Button variant="outline" className="gap-2" onClick={() => setGs1Settings(true)}><Barcode className="size-4" aria-hidden /> {t('gs1.settings')}</Button>
                    <Button asChild variant="outline" className="gap-2"><Link to="/settings/modules/custom-fields?entity=article"><SlidersHorizontal className="size-4" aria-hidden /> {t('customFields.manage')}</Link></Button>
                </> : undefined}
                actions={isAdmin() ? <Button className="gap-2" onClick={() => setEditing('new')}><Plus className="size-4" aria-hidden /> {t('articles.new')}</Button> : undefined} />
            <DataTableToolbar search={text} onSearch={setText} searchPlaceholder={t('articles.search')}
                filters={<CustomFilterMenu list={list} />}
                actions={<>
                    <CustomCsvButtons entity="article" query={list.query} canImport={isAdmin()} onImported={() => void refetch()} />
                    <ColumnVisibilityMenu {...cols} />
                </>} />
            <ActiveCustomFilters list={list} />
            <QueryState isLoading={isLoading} error={error} onRetry={() => void refetch()} errorTitle={t('articles.load_failed')}>
                {rows.length === 0 ? (
                    filtered ? <EmptyState icon={Search} title={t('articles.no_match')} description={t('articles.no_match_hint')} />
                        : <EmptyState icon={PackageSearch} title={t('articles.empty')} description={t('articles.empty_hint')}
                            action={isAdmin() ? <Button className="gap-2" onClick={() => setEditing('new')}><Plus className="size-4" aria-hidden /> {t('articles.new')}</Button> : undefined} />
                ) : (
                    <>
                        <div className="overflow-x-auto rounded-md border">
                            <Table>
                                <TableHeader>
                                    <TableRow>
                                        <TableHead>{t('articles.code')}</TableHead>
                                        {cols.isVisible('name') && <TableHead>{t('articles.name')}</TableHead>}
                                        {cols.isVisible('uom') && <TableHead>{t('articles.uom')}</TableHead>}
                                        {cols.isVisible('gtin') && <TableHead>{t('gs1.gtin')}</TableHead>}
                                        {cols.isVisible('active') && <TableHead>{t('articles.active')}</TableHead>}
                                        {list.defs.filter((d) => cols.isVisible(`cf.${d.key}`)).map((d) => <CustomSortHead key={d.key} d={d} list={list} />)}
                                        <TableHead className="w-32"><span className="sr-only">{t('common.actions')}</span></TableHead>
                                    </TableRow>
                                </TableHeader>
                                <TableBody>
                                    {page.visible.map((a) => (
                                        <TableRow key={a.id}>
                                            <TableCell className="font-medium">{a.code}</TableCell>
                                            {cols.isVisible('name') && <TableCell>{a.name}</TableCell>}
                                            {cols.isVisible('uom') && <TableCell>{a.uom}</TableCell>}
                                            {cols.isVisible('gtin') && <TableCell className="font-mono text-xs">{a.gtin}</TableCell>}
                                            {cols.isVisible('active') && <TableCell>{a.active ? <StatusBadge tone="good">{t('articles.yes')}</StatusBadge> : <StatusBadge tone="neutral">{t('articles.no')}</StatusBadge>}</TableCell>}
                                            {list.defs.filter((d) => cols.isVisible(`cf.${d.key}`)).map((d) => (
                                                <TableCell key={d.key}><CustomFieldValue def={d} value={a.custom?.[d.key]} lang={list.lang} /></TableCell>
                                            ))}
                                            <TableCell className="whitespace-nowrap text-right">
                                                {a.gtin && (
                                                    <Button variant="ghost" size="icon" className="size-9" onClick={() => setLabelOf(a)} aria-label={t('gs1.article_label', { code: a.code })}><QrCode className="size-4" /></Button>
                                                )}
                                                {isAdmin() && <>
                                                    <Button variant="ghost" size="icon" className="size-9" onClick={() => setEditing(a)} aria-label={t('articles.edit', { code: a.code })}><Pencil className="size-4" /></Button>
                                                    <Button variant="ghost" size="icon" className="size-9 text-status-critical" aria-label={t('articles.delete', { code: a.code })}
                                                        onClick={async () => { if (await confirmAction({ title: t('articles.delete_confirm', { code: a.code }), destructive: true })) del.mutate(a.id); }}>
                                                        <Trash2 className="size-4" />
                                                    </Button>
                                                </>}
                                            </TableCell>
                                        </TableRow>
                                    ))}
                                </TableBody>
                            </Table>
                        </div>
                        <DataTablePagination {...page} />
                    </>
                )}
            </QueryState>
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
            <DialogContent className="max-h-[90vh] max-w-2xl overflow-y-auto">
                <DialogHeader>
                    <DialogTitle>{article ? t('articles.edit', { code: article.code }) : t('articles.new')}</DialogTitle>
                    <DialogDescription>{t('articles.dialog_desc')}</DialogDescription>
                </DialogHeader>
                <div className="grid gap-4 sm:grid-cols-2">
                    <div className="grid gap-1.5"><Label htmlFor="art-code">{t('articles.code')}</Label>
                        <Input id="art-code" value={form.code} maxLength={80} onChange={(e) => setForm({ ...form, code: e.target.value })} /></div>
                    <div className="grid gap-1.5"><Label htmlFor="art-name">{t('articles.name')}</Label>
                        <Input id="art-name" value={form.name} maxLength={200} onChange={(e) => setForm({ ...form, name: e.target.value })} /></div>
                    <div className="grid gap-1.5"><Label htmlFor="art-uom">{t('articles.uom')}</Label>
                        <Input id="art-uom" value={form.uom} maxLength={20} onChange={(e) => setForm({ ...form, uom: e.target.value })} /></div>
                    <div className="grid gap-1.5"><Label htmlFor="art-gtin">{t('gs1.gtin')}</Label>
                        <Input id="art-gtin" inputMode="numeric" value={form.gtin} maxLength={18} placeholder={t('gs1.gtin_placeholder')}
                            onChange={(e) => setForm({ ...form, gtin: e.target.value })} aria-describedby="art-gtin-hint" />
                        <p id="art-gtin-hint" className="text-xs text-muted-foreground">{t('gs1.gtin_hint')}</p></div>
                    <div className="flex items-center justify-between gap-3 rounded-md border px-3"><Label htmlFor="art-active">{t('articles.active')}</Label>
                        <Switch id="art-active" checked={form.active} onCheckedChange={(v) => setForm({ ...form, active: v })} /></div>
                    <div className="grid gap-1.5 sm:col-span-2"><Label htmlFor="art-desc">{t('articles.description')}</Label>
                        <Input id="art-desc" value={form.description} maxLength={2000} onChange={(e) => setForm({ ...form, description: e.target.value })} /></div>
                </div>
                {cf.has && (
                    <div className="border-t pt-4">
                        <CustomFieldsForm {...cf.formProps} idPrefix="art-cf" />
                    </div>
                )}
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                    <Button disabled={!form.code.trim() || save.isPending} onClick={() => { if (cf.validate()) save.mutate(); }}>{t('common.save')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}
