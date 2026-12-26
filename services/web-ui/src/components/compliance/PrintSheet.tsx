import type { ReactNode } from 'react';
import { createPortal } from 'react-dom';
import { useTranslation } from 'react-i18next';
import { useAuthStore } from '@/stores/useAuthStore';

/**
 * What an auditor takes away on paper: the title, what the list covers, the
 * rows. Seen only by the printer, which would otherwise print the one screen
 * of the application that is in sight.
 */
export default function PrintSheet({ title, facts, children }: { title: string; facts: [label: string, value: ReactNode][]; children: ReactNode }) {
    const { t, i18n } = useTranslation();
    const user = useAuthStore((s) => s.user);
    return createPortal(
        <div className="hidden print:block print:text-black" data-testid="print-sheet">
            <style>{'@media print{@page{size:A4 landscape;margin:12mm}html,body{height:auto!important;overflow:visible!important;background:none!important}#root{display:none!important}}'}</style>
            <div className="mb-3 border-b-2 border-current pb-2">
                <p className="text-xl font-semibold">{title}</p>
                <dl className="mt-1 grid grid-cols-2 gap-x-8 text-xs">
                    {facts.map(([label, value]) => <div key={label} className="flex gap-2"><dt>{label}:</dt><dd className="min-w-0 break-all font-medium">{value}</dd></div>)}
                    <div className="flex gap-2"><dt>{t('compliance.print.by')}:</dt><dd className="font-medium">{user?.full_name || user?.username}, {new Date().toLocaleString(i18n.language)}</dd></div>
                </dl>
            </div>
            <div className="text-xs [&_*]:text-black [&_table]:text-xs [&_td]:border-b [&_td]:py-1 [&_td]:align-top [&_th]:bg-transparent [&_tr]:break-inside-avoid">{children}</div>
        </div>,
        document.body,
    );
}
