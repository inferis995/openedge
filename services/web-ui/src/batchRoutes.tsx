// The routes of ISA-88 batch control (docs/modules/BATCH.md), mounted by App.tsx.
import { Route } from 'react-router-dom';
import { lazyPage } from '@/lib/lazyPage';

const BatchesPage = lazyPage(() => import('@/pages/BatchesPage'));
const BatchRecipesPage = lazyPage(() => import('@/pages/BatchRecipesPage'));
const BatchEquipmentPage = lazyPage(() => import('@/pages/BatchEquipmentPage'));

export const batchRoutes = (
    <>
        <Route path="/batches" element={<BatchesPage />} />
        <Route path="/batches/:id" element={<BatchesPage />} />
        <Route path="/batch-recipes" element={<BatchRecipesPage />} />
        <Route path="/batch-recipes/:id" element={<BatchRecipesPage />} />
        <Route path="/batch-equipment" element={<BatchEquipmentPage />} />
    </>
);
