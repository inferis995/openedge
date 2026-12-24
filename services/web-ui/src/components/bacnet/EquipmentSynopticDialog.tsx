import { useId, useMemo, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useNavigate } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { equipmentApi } from '@/api/equipment';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Field, FormError } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import { QueryState } from '@/components/ui/page-state';
import { errorMessage } from '@/lib/waterForm';

interface Props {
  gatewayId: number;
  /** The unit's tags: those whose code or name starts with this. */
  prefix: string;
  defaultName: string;
  open: boolean;
  onClose: () => void;
}

// Reads a unit's tags as a piece of equipment (air handling unit, chiller…),
// lets the person confirm or correct which tag plays which role, and draws the
// unit's synoptic from that.
export function EquipmentSynopticDialog({ gatewayId, prefix, defaultName, open, onClose }: Props) {
  const { t, i18n } = useTranslation();
  const navigate = useNavigate();
  const id = useId();
  const [template, setTemplate] = useState<string>('');
  // The person's corrections to the proposal, for one template: a tag id, or
  // null for "no tag".
  const [override, setOverride] = useState<{ template: string; roles: Record<string, number | null> }>({ template: '', roles: {} });
  const [name, setName] = useState(defaultName);
  const [error, setError] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);
  const en = i18n.language.startsWith('en');

  const list = useQuery({ queryKey: ['equipment-templates'], queryFn: equipmentApi.templates, enabled: open });
  const templates = useMemo(() => list.data ?? [], [list.data]);
  const proposal = useQuery({
    queryKey: ['equipment-match', gatewayId, prefix, template],
    queryFn: () => equipmentApi.match(gatewayId, prefix, template || undefined),
    enabled: open,
  });
  const match = proposal.data;
  const best = match?.matches[0];

  const current = template || best?.template || '';
  const tpl = useMemo(() => templates.find(x => x.id === current), [templates, current]);
  const roles = useMemo(() => {
    const r: Record<string, number | null> = {};
    for (const a of best?.assigned ?? []) r[a.role] = a.tag_id;
    return override.template === current ? { ...r, ...override.roles } : r;
  }, [best, override, current]);
  const setRole = (role: string, tagId: number | null) =>
    setOverride({ template: current, roles: { ...(override.template === current ? override.roles : {}), [role]: tagId } });
  const tags = match?.tags ?? [];
  const bound = Object.entries(roles).filter(([, v]) => v != null) as [string, number][];

  const create = async () => {
    if (!tpl) return;
    setSaving(true);
    setError(null);
    try {
      const r = await equipmentApi.synoptic(gatewayId, tpl.id, Object.fromEntries(bound), name.trim());
      onClose();
      navigate(`/synoptics/${r.id}`);
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setSaving(false);
    }
  };

  return (
    <Dialog open={open} onOpenChange={(o) => !o && onClose()}>
      <DialogContent className="max-w-2xl">
        <DialogHeader>
          <DialogTitle>{t('equipment.title')}</DialogTitle>
          <DialogDescription>{t('equipment.hint')}</DialogDescription>
        </DialogHeader>
        <QueryState skeleton="form" isLoading={list.isLoading || proposal.isLoading} error={list.error ?? proposal.error}
          onRetry={() => { void list.refetch(); void proposal.refetch(); }}>
          <div className="space-y-5">
            <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
              <Field label={t('equipment.template')} htmlFor={`${id}t`}>
                <NativeSelect id={`${id}t`} value={current} onChange={(e) => setTemplate(e.target.value)} className="w-full">
                  {!tpl && <option value="" disabled>{t('equipment.choose_template')}</option>}
                  {templates.map(x => <option key={x.id} value={x.id}>{en ? x.name_en : x.name}</option>)}
                </NativeSelect>
              </Field>
              <Field label={t('equipment.name')} htmlFor={`${id}n`}>
                <Input id={`${id}n`} value={name} onChange={(e) => setName(e.target.value)} />
              </Field>
            </div>
            {!tpl ? <p className="text-sm text-muted-foreground">{t('equipment.not_recognized')}</p> : (
              <div className="divide-y border-y">
                {tpl.roles.map(role => (
                  <div key={role.id} className="grid items-center gap-x-4 gap-y-1.5 py-2.5 sm:grid-cols-[13rem_minmax(0,1fr)]">
                    <label htmlFor={`${id}-${role.id}`} className="text-sm font-medium">
                      {en ? role.label_en : role.label}
                      {role.required && <span className="font-normal text-muted-foreground"> ({t('equipment.required')})</span>}
                    </label>
                    <NativeSelect id={`${id}-${role.id}`} value={roles[role.id] != null ? String(roles[role.id]) : 'none'}
                      onChange={(e) => setRole(role.id, e.target.value === 'none' ? null : Number(e.target.value))}
                      className={roles[role.id] == null ? 'w-full text-muted-foreground' : 'w-full'}>
                      <option value="none">{t('equipment.none')}</option>
                      {tags.map(tag => <option key={tag.id} value={String(tag.id)}>{tag.name}{tag.unit ? ` (${tag.unit})` : ''}, {tag.code}</option>)}
                    </NativeSelect>
                  </div>
                ))}
              </div>
            )}
          </div>
        </QueryState>
        <FormError>{error}</FormError>
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
          <Button onClick={() => void create()} disabled={saving || !tpl || bound.length === 0 || !name.trim()}>
            {t('equipment.create', { count: bound.length })}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
