// The dialogs of a passive sensor (docs/modules/OT_IDS.md): registering it, its
// token (shown once), the client certificate it must present.
import { useState } from 'react';
import { useMutation } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Copy } from '@/components/icons';
import { idsApi, type Sensor } from '@/api/otIdsRisk';
import type { Options } from '@/api/otAssets';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Field } from '@/components/ui/field';
import { IconButton } from '@/components/ui/icon-button';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';

export function SensorDialog({ org, options, onClose, onCreated }: { org: number; options?: Options; onClose: () => void; onCreated: (s: Sensor) => void }) {
    const { t } = useTranslation();
    const [name, setName] = useState('');
    const [area, setArea] = useState(0);
    const [zone, setZone] = useState(0);
    const create = useMutation({
        mutationFn: () => idsApi.createSensor(org, { name, area_id: area || undefined, zone_id: zone || undefined }),
        onSuccess: onCreated, onError: (e) => showApiError(e, t('otids.set.save_failed')),
    });
    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-w-lg">
                <DialogHeader>
                    <DialogTitle>{t('otids.set.new_sensor')}</DialogTitle>
                    <DialogDescription>{t('otids.set.new_sensor_help')}</DialogDescription>
                </DialogHeader>
                <form className="contents" onSubmit={(e) => { e.preventDefault(); if (name.trim()) create.mutate(); }}>
                    <Field label={t('otids.set.name')} htmlFor="sn-name" hint={t('otids.set.name_help')}>
                        <Input id="sn-name" value={name} onChange={(e) => setName(e.target.value)} placeholder={t('otids.set.name_ph')} autoFocus />
                    </Field>
                    <div className="grid gap-4 sm:grid-cols-2">
                        <Field label={t('otids.set.zone')} htmlFor="sn-zone" optional>
                            <NativeSelect id="sn-zone" className="w-full" value={zone} onChange={(e) => setZone(Number(e.target.value))}>
                                <option value={0}>{t('otids.set.zone_none')}</option>
                                {(options?.zones ?? []).map((z) => <option key={z.id} value={z.id}>{z.name}</option>)}
                            </NativeSelect>
                        </Field>
                        <Field label={t('otids.set.area')} htmlFor="sn-area">
                            <NativeSelect id="sn-area" className="w-full" value={area} onChange={(e) => setArea(Number(e.target.value))}>
                                <option value={0}>{t('otids.set.area_first')}</option>
                                {(options?.areas ?? []).map((a) => <option key={a.id} value={a.id}>{a.name}</option>)}
                            </NativeSelect>
                        </Field>
                    </div>
                    <DialogFooter>
                        <Button type="button" variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                        <Button type="submit" disabled={!name.trim() || create.isPending}>{t('otids.set.create')}</Button>
                    </DialogFooter>
                </form>
            </DialogContent>
        </Dialog>
    );
}

export function CertDialog({ sensor, onClose, onSave }: { sensor: Sensor; onClose: () => void; onSave: (sha: string) => void }) {
    const { t } = useTranslation();
    const [sha, setSha] = useState(sensor.cert_sha256);
    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-w-xl">
                <DialogHeader>
                    <DialogTitle>{t('otids.set.cert_title', { name: sensor.name })}</DialogTitle>
                    <DialogDescription>{t('otids.set.cert_help')}</DialogDescription>
                </DialogHeader>
                <form className="contents" onSubmit={(e) => { e.preventDefault(); onSave(sha); }}>
                    <Field label={t('otids.set.cert_label')} htmlFor="sn-cert" optional hint={t('otids.set.cert_empty')}>
                        <Input id="sn-cert" className="font-mono text-xs" value={sha} onChange={(e) => setSha(e.target.value)} autoComplete="off" spellCheck={false} />
                    </Field>
                    <DialogFooter>
                        <Button type="button" variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                        <Button type="submit">{t('otids.set.cert_save')}</Button>
                    </DialogFooter>
                </form>
            </DialogContent>
        </Dialog>
    );
}

export function TokenDialog({ sensor, onClose }: { sensor: Sensor; onClose: () => void }) {
    const { t } = useTranslation();
    const origin = typeof window !== 'undefined' ? window.location.origin : 'https://openedge.example.com';
    const env = `OT_SENSOR_URL=${origin}\nOT_SENSOR_TOKEN=${sensor.token}\nOT_SENSOR_INTERFACE=eth1\ndocker compose --profile ot-sensor up -d ot-sensor`;
    const copy = (s: string) => void navigator.clipboard?.writeText(s).then(() => showApiSuccess(t('otids.set.copied')));
    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-w-xl">
                <DialogHeader>
                    <DialogTitle>{t('otids.set.token_title', { name: sensor.name })}</DialogTitle>
                    <DialogDescription>{t('otids.set.token_once')}</DialogDescription>
                </DialogHeader>
                <div className="flex items-start gap-2">
                    <code className="min-w-0 flex-1 break-all rounded-md bg-muted px-3 py-2 font-mono text-xs leading-5">{sensor.token}</code>
                    <IconButton icon={Copy} variant="outline" label={t('otids.set.copy_token')} onClick={() => copy(sensor.token ?? '')} />
                </div>
                <div className="space-y-2">
                    <p className="text-sm">{t('otids.set.token_how')}</p>
                    <div className="flex items-start gap-2">
                        <pre className="min-w-0 flex-1 overflow-x-auto rounded-md bg-muted px-3 py-2 font-mono text-xs leading-5">{env}</pre>
                        <IconButton icon={Copy} variant="outline" label={t('otids.set.copy_commands')} onClick={() => copy(env)} />
                    </div>
                </div>
                <DialogFooter><Button onClick={onClose}>{t('otids.set.token_saved')}</Button></DialogFooter>
            </DialogContent>
        </Dialog>
    );
}
