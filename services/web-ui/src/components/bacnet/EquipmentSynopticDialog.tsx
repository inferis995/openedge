import { useMemo, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useNavigate } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { equipmentApi } from '@/api/equipment';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';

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
  const [template, setTemplate] = useState<string>('');
  // The person's corrections to the proposal, for one template: a tag id, or
  // null for "no tag".
  const [override, setOverride] = useState<{ template: string; roles: Record<string, number | null> }>({ template: '', roles: {} });
  const [name, setName] = useState(defaultName);
  const [error, setError] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);
  const en = i18n.language.startsWith('en');

  const { data: templates = [] } = useQuery({ queryKey: ['equipment-templates'], queryFn: equipmentApi.templates, enabled: open });
  const { data: match, isLoading } = useQuery({
    queryKey: ['equipment-match', gatewayId, prefix, template],
    queryFn: () => equipmentApi.match(gatewayId, prefix, template || undefined),
    enabled: open,
  });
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
      setError((e as { response?: { data?: { error?: string } } })?.response?.data?.error ?? String(e));
    } finally {
      setSaving(false);
    }
  };

  return (
    <Dialog open={open} onOpenChange={(o) => !o && onClose()}>
      <DialogContent className="max-w-2xl max-h-[85vh] overflow-y-auto">
        <DialogHeader>
          <DialogTitle>{t('equipment.title')}</DialogTitle>
        </DialogHeader>
        {isLoading && <p className="text-sm text-muted-foreground">{t('equipment.reading')}</p>}
        {match && tpl && (
          <div className="space-y-3">
            <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
              <div className="grid gap-1">
                <Label className="text-xs">{t('equipment.template')}</Label>
                <Select value={tpl.id} onValueChange={(v) => setTemplate(v)}>
                  <SelectTrigger><SelectValue /></SelectTrigger>
                  <SelectContent>
                    {templates.map(x => <SelectItem key={x.id} value={x.id}>{en ? x.name_en : x.name}</SelectItem>)}
                  </SelectContent>
                </Select>
              </div>
              <div className="grid gap-1">
                <Label className="text-xs">{t('equipment.name')}</Label>
                <Input value={name} onChange={(e) => setName(e.target.value)} />
              </div>
            </div>
            <p className="text-xs text-muted-foreground">{t('equipment.hint')}</p>
            <div className="rounded-md border divide-y">
              {tpl.roles.map(role => (
                <div key={role.id} className="flex items-center gap-2 p-2">
                  <span className="text-xs w-48 shrink-0">
                    {en ? role.label_en : role.label}{role.required && <span className="text-destructive"> *</span>}
                  </span>
                  <Select value={roles[role.id] != null ? String(roles[role.id]) : 'none'}
                    onValueChange={(v) => setRole(role.id, v === 'none' ? null : Number(v))}>
                    <SelectTrigger className="h-8 text-xs"><SelectValue /></SelectTrigger>
                    <SelectContent>
                      <SelectItem value="none">{t('equipment.none')}</SelectItem>
                      {tags.map(tag => (
                        <SelectItem key={tag.id} value={String(tag.id)}>
                          {tag.name}{tag.unit ? ` (${tag.unit})` : ''} — {tag.code}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </div>
              ))}
            </div>
            {error && <p className="text-sm text-destructive">{error}</p>}
          </div>
        )}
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
