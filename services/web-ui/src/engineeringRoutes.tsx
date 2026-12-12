// The route of bulk engineering (docs/modules/ENGINEERING.md), mounted by App.tsx.
import { Route } from 'react-router-dom';

import EngineeringPage from '@/pages/EngineeringPage';

export const engineeringRoutes = <Route path="/engineering" element={<EngineeringPage />} />;
