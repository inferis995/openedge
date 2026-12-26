import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { newPen } from '@/lib/trendView';
import type { ChartPen, ChartSpec } from './chart/scene';
import { Stage } from './chart/stage';
import { LiveValue } from './LiveValue';

const pen = { ...newPen(1, 0), label: 'T1', tag: { name: 'T1', unit: 'bar', data_type: 'REAL', decimals: 1 } } as ChartPen;
const spec = { lang: 'it', tz: 'Europe/Rome', words: { yes: '', no: '', none: '' } } as unknown as ChartSpec;

describe('the value of a pen', () => {
    it('is a grey dash, without a unit, when it is not known', () => {
        render(<LiveValue pen={pen} stage={new Stage()} spec={spec} />);
        expect(screen.getByText('–').className).toContain('text-muted-foreground');
        expect(screen.queryByText('bar')).toBeNull();
    });
});
