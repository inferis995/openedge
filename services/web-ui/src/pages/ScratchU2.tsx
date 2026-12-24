import { useState } from 'react';
import { PeriodPicker } from '@/components/trend/PeriodPicker';
import { ExportDialog } from '@/components/trend/ExportDialog';
import { AnalysisPanel, type AnalysisView } from '@/components/trend/AnalysisPanel';
import { ReadingsTable } from '@/components/trend/ReadingsTable';
import { Button } from '@/components/ui/button';
import { resolvePeriod, type TrendPeriod } from '@/lib/trendPeriod';
const T = [
 { id: 1, name: 'temperatura', path: 'Sede / Reparto / plc1', unit: '°C', data_type: 'REAL' }, { id: 2, name: 'analisi_8h', path: 'Sede / Reparto / lab', unit: 'mg/l', data_type: 'REAL' },
 { id: 3, name: 'pompa_marcia', path: 'Sede / Reparto / plc1', unit: '', data_type: 'BOOL' }, { id: 4, name: 'contatore_energia', path: 'x', unit: 'kWh', data_type: 'REAL' },
 { id: 5, name: 'pressione_buchi', path: 'x', unit: 'bar', data_type: 'REAL' }, { id: 6, name: 'vibrazione', path: 'x', unit: 'mm/s', data_type: 'REAL' }, { id: 7, name: 'ricetta', path: 'x', unit: '', data_type: 'STRING' },
 { id: 8, name: 'stato_macchina', path: 'x', unit: '', data_type: 'INT' }, { id: 9, name: 'livello', path: 'x', unit: '%', data_type: 'REAL' }, { id: 10, name: 'costante', path: 'x', unit: '', data_type: 'REAL' }];
const C = ['#0074b9', '#d57113', '#00a692', '#64399d', '#835a00', '#af4687'];
export default function ScratchPage() {
  const q = new URLSearchParams(location.search);
  const ids = (q.get('tags') ?? '1,2,3').split(',').map(Number);
  const [p, setP] = useState<TrendPeriod>({ preset: (q.get('range') ?? '24h') as never });
  const [open, setOpen] = useState(q.get('export') === '1');
  const [view, setView] = useState<AnalysisView>((q.get('view') ?? 'stats') as AnalysisView);
  const [xy, setXy] = useState<[number, number]>();
  const [now] = useState(() => Date.now());
  const tz = q.get('tz') ?? 'Europe/Rome';
  const r = resolvePeriod(p, now, tz);
  const pens = ids.map((id, i) => ({ id, color: C[i % 6] }));
  const tab = q.get('tab') ?? 'analysis';
  return <div className="space-y-4"><div className="flex flex-wrap gap-2"><PeriodPicker value={p} onChange={setP} tz={tz} since={Date.UTC(2025, 11, 24)} /><Button onClick={() => setOpen(true)}>Esporta</Button></div>
   {tab === 'analysis' ? <AnalysisPanel pens={pens} period={r} tz={tz} view={view} onViewChange={setView} xy={xy} onXyChange={setXy} onInstant={(ms) => console.log('instant', ms)} />
    : <ReadingsTable pens={pens} period={r} tz={tz} onInstant={(ms) => console.log('instant', ms)} />}
   <ExportDialog open={open} onOpenChange={setOpen} tags={T.filter((t) => ids.includes(t.id))} period={'preset' in p && /^\d+[mhd]$/.test(p.preset) ? { start: `now-${p.preset}`, end: 'now' } : { start: r.from, end: r.to }} tz={tz} /></div>;
}
