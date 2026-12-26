// The forms of a zone and of a conduit (docs/modules/OT_ASSETS.md).
import { useState } from 'react';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { otApi, type Conduit, type Direction, type Rule, type Zone } from '@/api/otAssets';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Field } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import { Textarea } from '@/components/ui/textarea';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { parseRule, ruleText } from '@/lib/otAssets';

export function ZoneDialog({ org, zone, onClose }: { org: number; zone: Zone | null; onClose: () => void }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [name, setName] = useState(zone?.name ?? '');
    const [sl, setSl] = useState(zone?.sl_target ?? 2);
    const [desc, setDesc] = useState(zone?.description ?? '');
    const save = useMutation({
        mutationFn: () => otApi.saveZone(org, zone?.id ?? null, { name, sl_target: sl, description: desc }),
        onSuccess: () => { void qc.invalidateQueries({ queryKey: ['ota'] }); showApiSuccess(t('common.saved')); onClose(); },
        onError: (e) => showApiError(e, t('ota.zone.save_failed')),
    });
    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-w-lg">
                <DialogHeader>
                    <DialogTitle>{zone ? t('ota.zone.edit') : t('ota.zone.new')}</DialogTitle>
                    <DialogDescription>{t('ota.zone.form_help')}</DialogDescription>
                </DialogHeader>
                <form className="grid gap-4" onSubmit={(e) => { e.preventDefault(); if (name.trim()) save.mutate(); }}>
                    <Field label={t('ota.zone.name')} htmlFor="otz-n"><Input id="otz-n" value={name} autoFocus onChange={(e) => setName(e.target.value)} /></Field>
                    <Field label={t('ota.sl.wanted')} htmlFor="otz-s" hint={t('ota.sl.wanted_help')}>
                        <NativeSelect id="otz-s" className="w-full" value={sl} onChange={(e) => setSl(Number(e.target.value))}>
                            {[1, 2, 3, 4].map((s) => <option key={s} value={s}>SL {s}, {t(`ota.zone.sl.${s}`)}</option>)}
                        </NativeSelect>
                    </Field>
                    <Field label={t('ota.zone.description')} htmlFor="otz-d" optional><Textarea id="otz-d" rows={3} value={desc} onChange={(e) => setDesc(e.target.value)} /></Field>
                    <DialogFooter>
                        <Button type="button" variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                        <Button type="submit" disabled={!name.trim() || save.isPending}>{zone ? t('common.save') : t('ota.zone.create')}</Button>
                    </DialogFooter>
                </form>
            </DialogContent>
        </Dialog>
    );
}

export function ConduitDialog({ org, conduit, zones, assets, onClose }: {
    org: number; conduit: Conduit | null; zones: Zone[]; assets: { id: number; name: string; role: string }[]; onClose: () => void;
}) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [name, setName] = useState(conduit?.name ?? '');
    const [a, setA] = useState(conduit?.zone_a ?? zones[0]?.id ?? 0);
    const [b, setB] = useState(conduit?.zone_b ?? zones[1]?.id ?? 0);
    const [dir, setDir] = useState<Direction>(conduit?.direction ?? 'both');
    const [rules, setRules] = useState(conduit ? conduit.rules.map(ruleText).join(', ') : '');
    const [enf, setEnf] = useState(conduit?.enforced_by_asset_id ?? 0);
    const [sl, setSl] = useState(conduit?.sl_target ?? 0);
    const parsed = rules.split(',').map((s) => s.trim()).filter(Boolean).map(parseRule);
    const bad = parsed.some((r) => r === null);
    const save = useMutation({
        mutationFn: () => otApi.saveConduit(org, conduit?.id ?? null, {
            name, zone_a: a, zone_b: b, direction: dir, rules: parsed as Rule[], enforced_by_asset_id: enf || null, sl_target: sl || null,
        }),
        onSuccess: () => { void qc.invalidateQueries({ queryKey: ['ota'] }); showApiSuccess(t('common.saved')); onClose(); },
        onError: (e) => showApiError(e, t('ota.conduit.save_failed')),
    });
    const zoneSelect = (id: string, v: number, set: (n: number) => void) => (
        <NativeSelect id={id} className="w-full" value={v} onChange={(e) => set(Number(e.target.value))}>
            {zones.map((z) => <option key={z.id} value={z.id}>{z.name}</option>)}
        </NativeSelect>
    );
    const zoneName = (id: number) => zones.find((z) => z.id === id)?.name ?? '';
    const firewalls = assets.filter((x) => ['firewall', 'router', 'switch', 'gateway'].includes(x.role));
    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-w-xl">
                <DialogHeader>
                    <DialogTitle>{conduit ? t('ota.conduit.edit') : t('ota.conduit.new')}</DialogTitle>
                    <DialogDescription>{t('ota.conduit.form_help')}</DialogDescription>
                </DialogHeader>
                <form className="grid gap-4" onSubmit={(e) => { e.preventDefault(); if (!bad && a !== b) save.mutate(); }}>
                    <div className="grid gap-4 sm:grid-cols-2">
                        <Field label={t('ota.conduit.zone_a')} htmlFor="otc-a">{zoneSelect('otc-a', a, setA)}</Field>
                        <Field label={t('ota.conduit.zone_b')} htmlFor="otc-b" error={a === b ? t('ota.conduit.same_zone') : undefined}>{zoneSelect('otc-b', b, setB)}</Field>
                    </div>
                    <Field label={t('ota.conduit.direction')} htmlFor="otc-d">
                        <NativeSelect id="otc-d" className="w-full" value={dir} onChange={(e) => setDir(e.target.value as Direction)}>
                            <option value="both">{t('ota.conduit.dir_both')}</option>
                            <option value="a_to_b">{t('ota.conduit.dir_from_to', { from: zoneName(a), to: zoneName(b) })}</option>
                            <option value="b_to_a">{t('ota.conduit.dir_from_to', { from: zoneName(b), to: zoneName(a) })}</option>
                        </NativeSelect>
                    </Field>
                    <Field label={t('ota.conduit.rules')} htmlFor="otc-r" hint={t('ota.conduit.rules_help')} error={bad ? t('ota.conduit.rules_bad') : undefined}>
                        <Input id="otc-r" value={rules} onChange={(e) => setRules(e.target.value)} placeholder="s7comm:102/tcp, https, 161/udp" aria-invalid={bad} />
                    </Field>
                    <div className="grid gap-4 sm:grid-cols-2">
                        <Field label={t('ota.conduit.enforced_by')} htmlFor="otc-e" optional>
                            <NativeSelect id="otc-e" className="w-full" value={enf} onChange={(e) => setEnf(Number(e.target.value))}>
                                <option value={0}>{t('ota.conduit.no_device')}</option>{(firewalls.length ? firewalls : assets).map((x) => <option key={x.id} value={x.id}>{x.name}</option>)}
                            </NativeSelect>
                        </Field>
                        <Field label={t('ota.sl.wanted')} htmlFor="otc-s" optional>
                            <NativeSelect id="otc-s" className="w-full" value={sl} onChange={(e) => setSl(Number(e.target.value))}>
                                <option value={0}>{t('ota.sl.unset')}</option>{[1, 2, 3, 4].map((s) => <option key={s} value={s}>SL {s}</option>)}
                            </NativeSelect>
                        </Field>
                    </div>
                    <Field label={t('ota.conduit.name')} htmlFor="otc-n" optional hint={t('ota.conduit.name_help')}><Input id="otc-n" value={name} onChange={(e) => setName(e.target.value)} /></Field>
                    <DialogFooter>
                        <Button type="button" variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                        <Button type="submit" disabled={bad || a === b || save.isPending}>{conduit ? t('common.save') : t('ota.conduit.create')}</Button>
                    </DialogFooter>
                </form>
            </DialogContent>
        </Dialog>
    );
}
