import { useTranslation } from 'react-i18next';
import type { MbusRecord } from '@/api/mbus';
import { PointTable, Reading, SourceNote, TagCell } from '@/components/gateways/discovery';
import { TableCell, TableRow } from '@/components/ui/table';
import { recordName } from './meterNames';

/**
 * The records of a meter's last answer. A wired meter's tags name a record by
 * its place, a wireless one's by its header: it sends more than one telegram.
 */
export function MeterRecords({ address, wireless = false, records, imported, can, busy, onMake }: {
  /** The meter's part of the tag code. */
  address: string;
  wireless?: boolean;
  records: MbusRecord[];
  imported: number[];
  can: boolean;
  busy: boolean;
  onMake: (record: number) => void;
}) {
  const { t } = useTranslation();
  if (records.length === 0) return <SourceNote>{t('mbus.panel.no_records')}</SourceNote>;
  const done = new Set(imported);
  return (
    <PointTable nested heads={[
      { label: t('mbus.panel.col_record') }, { label: t('mbus.panel.col_value'), right: true },
      { label: t('mbus.panel.col_code') }, !wireless && { label: t('mbus.panel.col_key') }, { label: t('common.actions'), silent: true },
    ]}>
      {records.map((r) => {
        const { name, which } = recordName(r, t);
        const code = `${address}/${wireless ? r.key : r.index}`;
        return (
          <TableRow key={r.index}>
            <TableCell>
              <span className="font-medium">{name}{which && <span className="font-normal text-muted-foreground"> ({which})</span>}</span>
            </TableCell>
            <TableCell className="text-right">
              {r.error ? <span className="text-status-warning">{r.error}</span> : <Reading value={r.value} unit={r.unit} />}
            </TableCell>
            <TableCell className="font-mono text-muted-foreground max-sm:hidden!">{code}</TableCell>
            {!wireless && <TableCell className="font-mono text-muted-foreground max-sm:hidden!">{r.key}</TableCell>}
            <TableCell className="text-right">
              <TagCell imported={done.has(r.index)} can={can} busy={busy} onMake={() => onMake(r.index)} name={`${name}, ${code}`} />
            </TableCell>
          </TableRow>
        );
      })}
    </PointTable>
  );
}
