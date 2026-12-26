import type { ConnectorKind } from '@/api/mes';

/** Product names, the same in every language. */
export const KIND_LABELS: Record<ConnectorKind, string> = {
    csv: 'CSV',
    rest: 'REST (JSON)',
    sap: 'SAP S/4HANA (OData)',
    dynamics: 'Microsoft Dynamics 365',
    odoo: 'Odoo (JSON-RPC)',
};
