import type { ReactNode } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';

import { complianceApi, type ActionDef, type ActionSetting } from '@/api/compliance';
import { TagsField } from '@/components/automation/common';
import TagNames from './TagNames';
import { Checkbox } from '@/components/ui/checkbox';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { Switch } from '@/components/ui/switch';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { InfoTip } from '@/components/verticals/kit';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { useAuthStore } from '@/stores/useAuthStore';

/** Which actions want a signature, who may give it and with which meanings: a grid, saved cell by cell. */
export default function SignedActions() {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const { isAdmin } = useAuthStore();
    const locked = !isAdmin();
    const { data, error, refetch } = useQuery({ queryKey: ['esign-actions'], queryFn: complianceApi.actions });
    const save = useMutation({
        mutationFn: (s: ActionSetting) => complianceApi.saveAction(s),
        onSuccess: () => { qc.invalidateQueries({ queryKey: ['esign-actions'] }); showApiSuccess(t('compliance.saved')); },
        onError: (e) => showApiError(e, t('compliance.save_failed')),
    });
    if (!data) return error ? <ErrorState error={error} onRetry={() => void refetch()} /> : <PageSkeleton variant="table" rows={8} />;

    const it = i18n.language.startsWith('it');
    const rows = data.actions.flatMap((a) => {
        const s = data.settings.find((x) => x.action === a.key);
        if (!s) return [];
        const name = it ? a.name_it : a.name_en;
        const set = (p: Partial<ActionSetting>) => save.mutate({ ...s, ...p });
        const required = <Switch aria-label={`${name}: ${t('compliance.actions.required')}`} checked={s.required} disabled={locked} onCheckedChange={(v) => set({ required: v })} />;
        const two = a.two_person_applies ? <Switch aria-label={`${name}: ${t('compliance.actions.two_person')}`} checked={s.two_person} disabled={locked} onCheckedChange={(v) => set({ two_person: v })} /> : null;
        const meaning = (m: string) => (
            <Checkbox aria-label={`${name}: ${t(`compliance.meaning.${m}`)}`} disabled={locked} checked={s.meanings.includes(m)}
                onCheckedChange={(on) => {
                    // The last meaning stays: a signature always has one.
                    const next = on ? [...s.meanings, m] : s.meanings.filter((x) => x !== m);
                    if (next.length) set({ meanings: next });
                }} />
        );
        return [{ a, name, required, two, meaning, extra: extra(a, s, set) }];
    });

    function extra(a: ActionDef, s: ActionSetting, set: (p: Partial<ActionSetting>) => void): ReactNode {
        if (a.key === 'recipe.load') {
            return (
                <label className="flex items-center gap-2 text-sm">
                    <Checkbox checked={!!s.require_release} disabled={locked} onCheckedChange={(v) => set({ require_release: v })} />{t('compliance.actions.require_release')}
                </label>
            );
        }
        if (!a.scoped) return null;
        return (
            <div className="max-w-80 space-y-1 text-sm">
                <span className="flex items-center gap-1 text-muted-foreground">{s.tag_ids.length ? t('compliance.actions.gxp_tags') : t('compliance.actions.all_tags')}<InfoTip className="-my-1">{t('compliance.actions.gxp_help')}</InfoTip></span>
                {locked ? s.tag_ids.length > 0 && <TagNames ids={s.tag_ids} /> : <TagsField value={s.tag_ids} onChange={(ids) => set({ tag_ids: ids })} />}
            </div>
        );
    }

    return (
        <div className="space-y-3">
            <p className="max-w-[80ch] text-sm text-muted-foreground">{t('compliance.actions.help')}</p>
            <div className="rounded-lg border bg-card max-lg:hidden">
                <Table>
                    <TableHeader>
                        <TableRow>
                            <TableHead>{t('compliance.audit.action')}</TableHead>
                            <TableHead className="text-center">{t('compliance.actions.required')}</TableHead>
                            <TableHead className="border-r text-center"><span className="inline-flex items-center gap-1">{t('compliance.actions.two_person')}<InfoTip className="-my-1">{t('compliance.actions.two_person_help')}</InfoTip></span></TableHead>
                            {data.meanings.map((m) => <TableHead key={m} className="text-center">{t(`compliance.meaning.${m}`)}</TableHead>)}
                        </TableRow>
                    </TableHeader>
                    <TableBody>
                        {rows.map((r) => (
                            <TableRow key={r.a.key}>
                                <TableCell className="space-y-1.5"><span className="font-medium">{r.name}</span>{r.extra}</TableCell>
                                <TableCell className="text-center">{r.required}</TableCell>
                                <TableCell className="border-r text-center">{r.two ?? <span className="text-muted-foreground">–</span>}</TableCell>
                                {data.meanings.map((m) => <TableCell key={m} className="text-center">{r.meaning(m)}</TableCell>)}
                            </TableRow>
                        ))}
                    </TableBody>
                </Table>
            </div>
            <ul className="divide-y rounded-lg border bg-card lg:hidden">
                {rows.map((r) => (
                    <li key={r.a.key} className="space-y-3 p-4 text-sm">
                        <div className="flex items-start justify-between gap-4"><span className="text-base font-medium">{r.name}</span></div>
                        <div className="flex items-center justify-between gap-4"><span>{t('compliance.actions.required')}</span>{r.required}</div>
                        {r.two && <div className="flex items-center justify-between gap-4"><span>{t('compliance.actions.two_person')}</span>{r.two}</div>}
                        {r.extra}
                        <fieldset>
                            <legend className="mb-1 text-muted-foreground">{t('compliance.actions.meanings')}</legend>
                            <div className="grid grid-cols-2 gap-x-4">{data.meanings.map((m) => <label key={m} className="flex min-h-10 items-center gap-2">{r.meaning(m)}{t(`compliance.meaning.${m}`)}</label>)}</div>
                        </fieldset>
                    </li>
                ))}
            </ul>
        </div>
    );
}
