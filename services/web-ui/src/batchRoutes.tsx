// The routes of ISA-88 batch control (docs/modules/BATCH.md), mounted by App.tsx.
import { Route } from 'react-router-dom';

import BatchesPage from '@/pages/BatchesPage';
import BatchRecipesPage from '@/pages/BatchRecipesPage';
import BatchEquipmentPage from '@/pages/BatchEquipmentPage';

export const batchRoutes = (
    <>
        <Route path="/batches" element={<BatchesPage />} />
        <Route path="/batches/:id" element={<BatchesPage />} />
        <Route path="/batch-recipes" element={<BatchRecipesPage />} />
        <Route path="/batch-recipes/:id" element={<BatchRecipesPage />} />
        <Route path="/batch-equipment" element={<BatchEquipmentPage />} />
    </>
);
