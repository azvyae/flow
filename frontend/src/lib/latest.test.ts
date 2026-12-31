import { describe, expect, it } from 'vitest';
import { latest } from './latest';

function gate() {
  const sent: number[] = [];
  const answers: { resolve: () => void; reject: (error: Error) => void }[] = [];
  const send = latest((value: number) => {
    sent.push(value);
    return new Promise<void>((resolve, reject) => answers.push({ resolve, reject }));
  });
  return { sent, answers, send };
}

describe('latest', () => {
  it('sends one value at a time and ends on the newest', async () => {
    const { sent, answers, send } = gate();
    const first = send(1);
    await Promise.all([send(2), send(3)]);
    expect(sent).toEqual([1]);
    answers[0].resolve();
    await Promise.resolve();
    await Promise.resolve();
    expect(sent).toEqual([1, 3]);
    answers[1].resolve();
    await first;
    void send(4);
    expect(sent).toEqual([1, 3, 4]);
  });

  it('reports a failure and works again afterwards', async () => {
    const { sent, answers, send } = gate();
    const first = send(1);
    answers[0].reject(new Error('refused'));
    await expect(first).rejects.toThrow('refused');
    void send(2);
    expect(sent).toEqual([1, 2]);
  });
});
