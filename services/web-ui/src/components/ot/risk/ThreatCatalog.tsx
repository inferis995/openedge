// The threats a risk can start from (docs/modules/OT_RISK.md): the shipped
// catalog and the organization's own, each opening on its details.
import { Fragment, useMemo, useState } from 'react';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { ChevronRight, Flame, Plus, Trash2 } from '@/components/icons';
import { riskApi, type Scales, type Text, type Threat } from '@/api/otIdsRisk';
import { RowActions } from '@/components/table/RowActions';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { DetailItem, DetailList } from '@/components/ui/detail-list';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { Field } from '@/components/ui/field';
import { SearchInput, Toolbar } from '@/components/ui/filters';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Textarea } from '@/components/ui/textarea';
import { Section } from '@/components/verticals/kit';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { cn } from '@/lib/utils';

type Lang = 'it' | 'en';
const none = <span className="text-muted-foreground">–</span>;

export function ThreatCatalog({ org, writer, threats, scales, lang }: { org: number; writer: boolean; threats: Threat[]; scales: Scales; lang: Lang }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [q, setQ] = useState('');
    const [open, setOpen] = useState<string | null>(null);
    const [adding, setAdding] = useState(false);
    const txt = (x: Text) => x[lang] || x.it;
    const rows = useMemo(() => threats.filter((x) => !q || `${x.key} ${x.name[lang] || x.name.it} ${x.description[lang] || x.description.it}`.toLowerCase().includes(q.toLowerCase())), [threats, q, lang]);
    const likelihood = (l: number) => { const x = scales.likelihood.find((y) => y.level === l); return x ? `${l} ${txt(x.name)}` : String(l); };
    /** An impact as the scales say it: "4 Grave". */
    const impact = (key: string, l: number) => { const x = scales.impacts.find((c) => c.key === key)?.levels.find((y) => y.level === l); return x ? `${l} ${txt(x.name)}` : String(l); };
    const category = (key: string) => { const c = scales.impacts.find((x) => x.key === key); return c ? txt(c.name) : key; };
    const worst = (x: Threat) => {
        const all = Object.entries(x.impacts ?? {});
        const top = Math.max(0, ...all.map(([, v]) => v));
        return { top, on: all.filter(([, v]) => v === top).map(([k]) => category(k)).join(', ') };
    };
    const remove = async (x: Threat) => {
        if (!(await confirmAction({ title: t('otrisk.set.threat_delete_q'), description: t('otrisk.set.threat_delete_help'), confirmLabel: t('otrisk.set.threat_delete'), destructive: true }))) return;
        try { await riskApi.removeThreat(org, x.id as number); void qc.invalidateQueries({ queryKey: ['otrisk'] }); } catch (e) { showApiError(e, t('otrisk.save_failed')); }
    };
    return (
        <Section title={t('otrisk.set.threats')} description={t('otrisk.set.threats_help')}
            actions={writer && <Button variant="outline" onClick={() => setAdding(true)}><Plus className="size-4" aria-hidden />{t('otrisk.set.add_threat')}</Button>}>
            <Toolbar><SearchInput value={q} onValueChange={setQ} placeholder={t('otrisk.set.search_threat')} /></Toolbar>
            {rows.length === 0 ? <div className="rounded-lg border bg-card"><EmptyState icon={Flame} title={t('empty.no_match')} /></div> : (
                <div className="overflow-hidden rounded-lg border bg-card"><Table>
                    <TableHeader><TableRow>
                        <TableHead>{t('otrisk.set.key')}</TableHead><TableHead>{t('otrisk.threat')}</TableHead><TableHead>{t('otrisk.likelihood')}</TableHead>
                        <TableHead>{t('otrisk.set.worst_impact')}</TableHead><TableHead className="text-right">{t('otrisk.set.attacker')}</TableHead>
                        {writer && threats.some((x) => x.custom) && <TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>}
                    </TableRow></TableHeader>
                    <TableBody>{rows.map((x) => {
                        const w = worst(x);
                        const on = open === x.key;
                        return (
                            <Fragment key={x.key}>
                                <TableRow className={cn('cursor-pointer', on && 'border-b-0')} onClick={() => setOpen(on ? null : x.key)}>
                                    <TableCell className="whitespace-nowrap font-mono text-xs max-sm:hidden!">{x.key}</TableCell>
                                    <TableCell><button type="button" aria-expanded={on} className="flex items-start gap-1.5 text-left font-medium hover:underline">
                                        <ChevronRight size={16} className={cn('mt-0.5 shrink-0 text-muted-foreground transition-transform', on && 'rotate-90')} aria-hidden />
                                        <span>{txt(x.name)}{x.custom && <Badge variant="outline" className="ml-2">{t('otrisk.set.own')}</Badge>}
                                            <span className="mt-0.5 block text-xs font-normal text-muted-foreground sm:hidden">{x.key}, {t('otrisk.set.attacker').toLowerCase()} SL {x.attacker_sl}</span></span></button></TableCell>
                                    <TableCell className="whitespace-nowrap">{likelihood(x.likelihood)}</TableCell>
                                    <TableCell>{w.top ? <div>{w.top}<span className="ml-2 text-xs text-muted-foreground">{w.on}</span></div> : none}</TableCell>
                                    <TableCell className="whitespace-nowrap text-right max-sm:hidden!">SL {x.attacker_sl}</TableCell>
                                    {writer && threats.some((y) => y.custom) && <TableCell>{x.custom && x.id && <RowActions label={txt(x.name)} actions={[{ id: 'delete', label: t('otrisk.set.threat_delete'), icon: Trash2, destructive: true, onSelect: () => void remove(x) }]} />}</TableCell>}
                                </TableRow>
                                {on && (
                                    <TableRow className="hover:bg-transparent">
                                        <TableCell colSpan={6} className="pb-5 pt-0">
                                            <div className="w-full space-y-4 text-left text-sm sm:max-w-4xl">
                                                <p className="max-w-[80ch]">{txt(x.description)}</p>
                                                <div className="grid gap-x-10 gap-y-4 md:grid-cols-2">
                                                    <div><h4 className="font-semibold">{t('otrisk.set.impacts')}</h4>
                                                        <DetailList>{Object.entries(x.impacts ?? {}).map(([k, v]) => <DetailItem key={k} label={category(k)}>{impact(k, v)}</DetailItem>)}</DetailList></div>
                                                    <div><h4 className="font-semibold">{t('otrisk.set.typical')}</h4>
                                                        {(x.countermeasures ?? []).length === 0 ? <p className="py-2 text-muted-foreground">–</p>
                                                            : <ul className="divide-y">{x.countermeasures.map((c) => <li key={c.it} className="py-2">{txt(c)}</li>)}</ul>}
                                                        {(x.frs ?? []).length > 0 && <p className="mt-2 text-xs text-muted-foreground">{t('otrisk.set.frs', { frs: x.frs.join(', ') })}</p>}</div>
                                                </div>
                                            </div>
                                        </TableCell>
                                    </TableRow>
                                )}
                            </Fragment>
                        );
                    })}</TableBody>
                </Table></div>
            )}
            {adding && <ThreatDialog org={org} scales={scales} lang={lang} onClose={() => setAdding(false)} />}
        </Section>
    );
}

function ThreatDialog({ org, scales, lang, onClose }: { org: number; scales: Scales; lang: Lang; onClose: () => void }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [f, setF] = useState({ name: '', description: '', likelihood: 3, attacker_sl: 2, impacts: {} as Record<string, number>, countermeasures: '', detectable: true });
    const txt = (x: Text) => x[lang] || x.it;
    const save = useMutation({
        mutationFn: () => riskApi.saveThreat(org, null, { ...f, countermeasures: f.countermeasures.split('\n').map((x) => x.trim()).filter(Boolean) }),
        onSuccess: () => { void qc.invalidateQueries({ queryKey: ['otrisk'] }); showApiSuccess(t('otrisk.set.threat_added')); onClose(); }, onError: (e) => showApiError(e, t('otrisk.save_failed')),
    });
    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-w-2xl">
                <DialogHeader>
                    <DialogTitle>{t('otrisk.set.new_threat')}</DialogTitle>
                    <DialogDescription>{t('otrisk.set.new_threat_help')}</DialogDescription>
                </DialogHeader>
                <form className="contents" onSubmit={(e) => { e.preventDefault(); if (f.name.trim()) save.mutate(); }}>
                    <div className="grid gap-4 sm:grid-cols-2">
                        <Field className="sm:col-span-2" label={t('otrisk.set.threat_name')} htmlFor="th-name"><Input id="th-name" autoFocus value={f.name} onChange={(e) => setF({ ...f, name: e.target.value })} /></Field>
                        <Field className="sm:col-span-2" label={t('otrisk.scenario')} htmlFor="th-desc" optional><Textarea id="th-desc" rows={3} value={f.description} onChange={(e) => setF({ ...f, description: e.target.value })} /></Field>
                        <Field label={t('otrisk.likelihood')} htmlFor="th-l">
                            <NativeSelect id="th-l" className="w-full" value={f.likelihood} onChange={(e) => setF({ ...f, likelihood: Number(e.target.value) })}>
                                {scales.likelihood.map((l) => <option key={l.level} value={l.level}>{l.level} {txt(l.name)}</option>)}
                            </NativeSelect></Field>
                        <Field label={t('otrisk.set.attacker_level')} htmlFor="th-sl">
                            <NativeSelect id="th-sl" className="w-full" value={f.attacker_sl} onChange={(e) => setF({ ...f, attacker_sl: Number(e.target.value) })}>
                                {[1, 2, 3, 4].map((n) => <option key={n} value={n}>{t(`otrisk.set.sl_${n}`)}</option>)}
                            </NativeSelect></Field>
                        {scales.impacts.map((c) => (
                            <Field key={c.key} label={t('otrisk.impact_on', { on: txt(c.name) })} htmlFor={`th-i-${c.key}`}>
                                <NativeSelect id={`th-i-${c.key}`} className="w-full" value={f.impacts[c.key] ?? 0}
                                    onChange={(e) => { const v = Number(e.target.value); const m = { ...f.impacts }; if (v) m[c.key] = v; else delete m[c.key]; setF({ ...f, impacts: m }); }}>
                                    <option value={0}>{t('otrisk.not_rated')}</option>
                                    {c.levels.map((l) => <option key={l.level} value={l.level}>{l.level} {txt(l.name)}</option>)}
                                </NativeSelect></Field>
                        ))}
                        <Field className="sm:col-span-2" label={t('otrisk.set.typical')} htmlFor="th-cm" optional hint={t('otrisk.set.cm_lines')}><Textarea id="th-cm" rows={3} value={f.countermeasures} onChange={(e) => setF({ ...f, countermeasures: e.target.value })} /></Field>
                    </div>
                    <DialogFooter>
                        <Button type="button" variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                        <Button type="submit" disabled={!f.name.trim() || save.isPending}>{t('otrisk.set.add_threat')}</Button>
                    </DialogFooter>
                </form>
            </DialogContent>
        </Dialog>
    );
}
