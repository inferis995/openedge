import apiClient from './client';

export interface EquipmentRole {
  id: string;
  label: string;
  label_en: string;
  kinds: string[];
  required: boolean;
  widget: string;
  command?: boolean;
}

export interface EquipmentTemplate {
  id: string;
  name: string;
  name_en: string;
  description: string;
  roles: EquipmentRole[];
}

export interface EquipmentAssignment {
  role: string;
  label: string;
  required: boolean;
  tag_id: number;
  tag_name: string;
  score: number;
}

export interface EquipmentMatch {
  template: string;
  name: string;
  score: number;
  assigned: EquipmentAssignment[];
  missing: string[] | null;
  unused: number[] | null;
}

export interface EquipmentCandidate {
  id: number;
  name: string;
  code: string;
  unit: string;
  data_type: string;
}

export const equipmentApi = {
  templates: () => apiClient.get<EquipmentTemplate[]>('/equipment/templates').then(r => r.data),
  match: (gatewayId: number, prefix: string, template?: string) =>
    apiClient
      .post<{ matches: EquipmentMatch[]; tags: EquipmentCandidate[] }>('/equipment/match', { gateway_id: gatewayId, prefix, template })
      .then(r => r.data),
  synoptic: (gatewayId: number, template: string, roles: Record<string, number>, name: string) =>
    apiClient
      .post<{ id: number }>('/equipment/synoptic', { gateway_id: gatewayId, template, roles, name })
      .then(r => r.data),
};
