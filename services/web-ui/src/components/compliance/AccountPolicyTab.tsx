import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';

import { complianceApi, type AccountPolicy } from '@/api/compliance';
import { usersApi } from '@/api/users';
import { NumberField, PeopleList, SwitchRow } from '@/components/quality/settingsParts';
import { SettingsCard } from '@/components/settings/SettingsCard';
import { SaveBar } from '@/components/settings/SettingsForm';
import { Button } from '@/components/ui/button';
import { NativeSelect } from '@/components/ui/native-select';
import { QueryState } from '@/components/ui/page-state';
import { Section } from '@/components/verticals/kit';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';

type NumberKey = 'min_password_length' | 'password_classes' | 'password_max_age_days' | 'session_idle_minutes' | 'reauth_interval_minutes' | 'access_review_days';

/** The rules an account that signs must follow, and the accounts that several people share. */
export default function AccountPolicyTab() {
    const { data, isLoading, error, refetch } = useQuery({ queryKey: ['esign-policy'], queryFn: complianceApi.accountPolicy });
    return (
        <QueryState isLoading={isLoading} error={data ? undefined : error} onRetry={() => void refetch()} skeleton="form">
            {data && (
                <div className="space-y-6">
                    <PolicyForm key={JSON.stringify(data.policy)} initial={data.policy} />
                    <SharedAccounts accounts={data.shared_accounts} />
                </div>
            )}
        </QueryState>
    );
}

function PolicyForm({ initial }: { initial: AccountPolicy }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [p, setP] = useState<AccountPolicy>(initial);
    const save = useMutation({
        mutationFn: () => complianceApi.saveAccountPolicy(p),
        onSuccess: () => { qc.invalidateQueries({ queryKey: ['esign-policy'] }); showApiSuccess(t('compliance.saved')); },
        onError: (e) => showApiError(e, t('compliance.save_failed')),
    });
    const dirty = (Object.keys(p) as (keyof AccountPolicy)[]).some((k) => p[k] !== initial[k]);
    const num = (k: NumberKey, name: string, unit?: string, max?: number) => (
        <NumberField id={`pol-${name}`} label={t(`compliance.policy.${name}`)} hint={t(`compliance.policy.${name}_help`)} unit={unit && t(`compliance.policy.${unit}`)}
            min={0} max={max} value={p[k]} onChange={(v) => setP({ ...p, [k]: v })} />
    );
    return (
        <SettingsCard title={t('compliance.policy.title')} description={t('compliance.policy.help')}
            footer={<SaveBar className="w-full" dirty={dirty} saving={save.isPending} onSave={() => save.mutate()} onReset={() => setP(initial)} />}>
            <div className="grid gap-x-8 gap-y-5 sm:grid-cols-2 xl:grid-cols-3">
                {num('min_password_length', 'min_length', 'chars')}
                {num('password_classes', 'classes', undefined, 4)}
                {num('password_max_age_days', 'max_age', 'days')}
                {num('session_idle_minutes', 'idle', 'minutes')}
                {num('reauth_interval_minutes', 'reauth', 'minutes')}
                {num('access_review_days', 'review_days', 'days')}
            </div>
            <div className="mt-4 border-t pt-1">
                <SwitchRow id="pol-shared" label={t('compliance.policy.forbid_shared')} checked={p.forbid_shared_accounts} onChange={(v) => setP({ ...p, forbid_shared_accounts: v })} />
            </div>
        </SettingsCard>
    );
}

function SharedAccounts({ accounts }: { accounts: { id: number; username: string }[] }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [picked, setPicked] = useState('');
    const users = useQuery({ queryKey: ['users'], queryFn: usersApi.list, staleTime: 60_000 });
    const shared = useMutation({
        mutationFn: ({ id, on }: { id: number; on: boolean }) => complianceApi.setShared(id, on),
        onSuccess: () => { qc.invalidateQueries({ queryKey: ['esign-policy'] }); setPicked(''); },
        onError: (e) => showApiError(e, t('compliance.save_failed')),
    });
    const others = (users.data ?? []).filter((u) => !accounts.some((a) => a.id === u.id));
    return (
        <Section title={t('compliance.policy.shared_accounts')} description={t('compliance.policy.shared_help')}>
            <PeopleList people={accounts.map((u) => ({ id: u.id, name: u.username }))} empty={t('compliance.policy.no_shared')}
                onRemove={(id) => shared.mutate({ id, on: false })} removeLabel={(name) => t('compliance.policy.unmark_shared', { name })}>
                <NativeSelect className="w-full sm:w-72" aria-label={t('compliance.audit.user')} value={picked} onChange={(e) => setPicked(e.target.value)}>
                    <option value="">{t('compliance.policy.pick_user')}</option>
                    {others.map((u) => <option key={u.id} value={u.id}>{u.full_name ? `${u.full_name} (${u.username})` : u.username}</option>)}
                </NativeSelect>
                <Button variant="outline" disabled={!Number(picked) || shared.isPending} onClick={() => shared.mutate({ id: Number(picked), on: true })}>{t('compliance.policy.mark_shared')}</Button>
            </PeopleList>
        </Section>
    );
}
