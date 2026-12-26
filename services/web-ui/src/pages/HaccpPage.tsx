import { useState } from 'react';
import { Link } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { Plus, Printer } from '@/components/icons';

import type { CCP, Deviation } from '@/api/compliance';
import CorrectiveDialog from '@/components/compliance/CorrectiveDialog';
import HaccpDeviations from '@/components/compliance/HaccpDeviations';
import HaccpOverview from '@/components/compliance/HaccpOverview';
import HaccpPoints from '@/components/compliance/HaccpPoints';
import HaccpRecords from '@/components/compliance/HaccpRecords';
import { Button } from '@/components/ui/button';
import { MoreActions } from '@/components/ui/more-actions';
import { PageHeader } from '@/components/ui/page-header';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { useAuthStore } from '@/stores/useAuthStore';

const NEW: Partial<CCP> = { kind: 'cold_room', unit: '°C', limit_max: 4, interval_minutes: 15, deviation_delay_s: 300, enabled: true };

/** HACCP: the control points now, deviations and corrective actions, setup, records. */
const HaccpPage = () => {
    const { t } = useTranslation();
    const { isAdmin } = useAuthStore();
    const [tab, setTab] = useState('status');
    const [acting, setActing] = useState<Deviation | null>(null);
    const [edit, setEdit] = useState<Partial<CCP> | null>(null);
    const add = isAdmin() ? () => { setTab('ccps'); setEdit({ ...NEW }); } : undefined;
    const setup = tab === 'ccps' && !!add;
    return (
        <div className="space-y-6">
            <PageHeader
                title={t('haccp.title')}
                description={t('haccp.subtitle')}
                actions={<>
                    <Button asChild variant={setup ? 'outline' : 'default'}><Link to="/haccp/reading">{t('haccp.reading.open')}</Link></Button>
                    {setup && <Button onClick={add}><Plus size={16} /> {t('haccp.new')}</Button>}
                    {tab === 'records' && <MoreActions actions={[{ id: 'print', label: t('compliance.print.button'), icon: Printer, onSelect: () => window.setTimeout(() => window.print(), 100) }]} />}
                </>}
            />
            <Tabs value={tab} onValueChange={setTab}>
                <TabsList>
                    <TabsTrigger value="status">{t('haccp.tab.status')}</TabsTrigger>
                    <TabsTrigger value="deviations">{t('haccp.tab.deviations')}</TabsTrigger>
                    <TabsTrigger value="records">{t('haccp.tab.records')}</TabsTrigger>
                    <TabsTrigger value="ccps">{t('haccp.tab.ccps')}</TabsTrigger>
                </TabsList>
                <TabsContent value="status"><HaccpOverview onAction={setActing} onNew={add} /></TabsContent>
                <TabsContent value="deviations"><HaccpDeviations onAction={setActing} /></TabsContent>
                <TabsContent value="records"><HaccpRecords /></TabsContent>
                <TabsContent value="ccps"><HaccpPoints edit={edit} setEdit={setEdit} onNew={add} /></TabsContent>
            </Tabs>
            <CorrectiveDialog deviation={acting} onClose={() => setActing(null)} />
        </div>
    );
};

export default HaccpPage;
