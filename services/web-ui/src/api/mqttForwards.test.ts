import { describe, expect, it } from 'vitest';
import { forwardTopicExample } from './mqttForwards';

describe('forwardTopicExample', () => {
  it('shows where a value arrives at the receiver', () => {
    expect(forwardTopicExample(' /sede/bms/ ', '<site>/<tag>')).toBe('sede/bms/<site>/<tag>');
    expect(forwardTopicExample('', '<site>/<tag>')).toBe('<site>/<tag>');
  });
});
