// The route of bulk engineering (docs/modules/ENGINEERING.md), mounted by App.tsx.
import { Route } from 'react-router-dom';
import { lazyPage } from '@/lib/lazyPage';

const EngineeringPage = lazyPage(() => import('@/pages/EngineeringPage'));

export const engineeringRoutes = <Route path="/engineering" element={<EngineeringPage />} />;
