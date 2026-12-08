export function fuzzyScore(query: string, text: string): number | null {
  const terms = query.trim().split(/\s+/).filter(Boolean);
  if (terms.length > 1) {
    let total = 0;
    for (const term of terms) {
      const s = termScore(term, text);
      if (s === null) return null;
      total += s;
    }
    return total;
  }
  return termScore(terms[0] ?? "", text);
}

function termScore(query: string, text: string): number | null {
  const q = query.toLowerCase();
  if (!q) return 0;
  const t = text.toLowerCase();
  const direct = t.indexOf(q);
  if (direct >= 0) return 1000 - direct * 2 - (t.length - q.length) * 0.1 + (direct === 0 || /\W/.test(t[direct - 1]) ? 200 : 0);
  let score = 0;
  let ti = 0;
  let streak = 0;
  for (let qi = 0; qi < q.length; qi++) {
    const ch = q[qi];
    if (ch === " ") continue;
    const found = t.indexOf(ch, ti);
    if (found < 0) return null;
    streak = found === ti ? streak + 1 : 0;
    score += 10 + streak * 6 - Math.min(found - ti, 10) + (found === 0 || /\W/.test(t[found - 1]) ? 8 : 0);
    ti = found + 1;
  }
  return score - t.length * 0.05;
}

export function fuzzyFilter<T>(items: readonly T[], query: string, text: (item: T) => string, limit = 50): T[] {
  if (!query.trim()) return items.slice(0, limit);
  const scored: { item: T; score: number }[] = [];
  for (const item of items) {
    const s = fuzzyScore(query.trim(), text(item));
    if (s !== null) scored.push({ item, score: s });
  }
  scored.sort((a, b) => b.score - a.score);
  return scored.slice(0, limit).map((s) => s.item);
}
