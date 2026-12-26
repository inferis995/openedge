import { useTranslation } from 'react-i18next';
import type { MbusRecord } from '@/api/mbus';
import { PointTable, Reading, SourceNote, TagCell } from '@/components/gateways/discovery';
import { TableCell, TableRow } from '@/components/ui/table';
import { recordName } from './meterNames';

/** The records of a meter's last answer, wired or wireless. */
export function MeterRecords({ address, records, imported, can, busy, onMake }: {
  /** The meter's part of the tag code. */
  address: string;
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
      { label: t('mbus.panel.col_code') }, { label: t('common.actions'), silent: true },
    ]}>
      {records.map((r) => {
        const { name, which } = recordName(r, t);
        return (
          <TableRow key={r.index}>
            <TableCell><span className="font-medium">{name}{which && <span className="font-normal text-muted-foreground"> ({which})</span>}</span></TableCell>
            <TableCell className="text-right"><Reading value={r.value} unit={r.unit} /></TableCell>
            <TableCell className="font-mono text-muted-foreground max-sm:hidden!">{address}/{r.index}</TableCell>
            <TableCell className="text-right">
              <TagCell imported={done.has(r.index)} can={can} busy={busy} onMake={() => onMake(r.index)} name={`${name}, ${address}/${r.index}`} />
            </TableCell>
          </TableRow>
        );
      })}
    </PointTable>
  );
}
