import { describe, expect, it } from 'vitest';
import { forwardTopicExample } from './mqttForwards';

describe('forwardTopicExample', () => {
  it('shows where a value arrives at the receiver', () => {
    expect(forwardTopicExample(' /aeroporto/bms/ ')).toBe('aeroporto/bms/<sito>/<area>/<gateway>/<tag>');
    expect(forwardTopicExample('')).toBe('<sito>/<area>/<gateway>/<tag>');
  });
});
