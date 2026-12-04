import { marked, type Tokens } from "marked";
import { withoutProviderNames } from "./vendorNeutral";

// CommonMark rejects a closing ** that follows punctuation and precedes a letter, so "**确认条件：**文字" shows its asterisks; move the punctuation outside.
// shortcut: a bold label holding a code span or a line break (**确认 `SPY` 条件：**, **确认\n条件：**) keeps its asterisks, and an escaped \** is read as an opener; handle them if model output starts showing either.
export function cjkEmphasis(text: string): string {
  const bold = (prose: string) => prose.replace(/\*\*([^*\n]+?)\*\*/g, (b, inner: string, at: number, s: string) => {
    const rest = inner.replace(/[：，。；、！？”’）]+$/, '');
    return rest && rest !== inner && /[^\s*]/.test(s[at + b.length] ?? '') ? `**${rest}**${inner.slice(rest.length)}` : b;
  });
  const lines = text.split('\n'), out: string[] = [];
  let fence = '', code = false, prose: string[] = [];
  const flush = () => {
    const chunk = prose.join('\n');
    let end = 0, res = '';
    for (const m of chunk.matchAll(/(?<!`)(`+)(?!`)[\s\S]*?(?<!`)\1(?!`)/g)) res += bold(chunk.slice(end, m.index)) + m[0], end = m.index! + m[0].length;
    if (prose.length) out.push(res + bold(chunk.slice(end)));
    prose = [];
  };
  lines.forEach((line, i) => {
    const marker = /^ {0,3}(`{3,}|~{3,})/.exec(line)?.[1] ?? '';
    const closes = marker && marker[0] === fence[0] && marker.length >= fence.length && line.trim() === marker;
    const indented = /^( {4}|\t)/.test(line) && /\S/.test(line) && (code || !/\S/.test(lines[i - 1] ?? ''));
    if (fence || marker || indented) {
      flush();
      out.push(line);
      fence = fence ? (closes ? '' : fence) : marker;
      code = !fence && !marker && indented;
    } else (code = false), prose.push(line);
  });
  flush();
  return out.join('\n');
}

// Only links to the in-app method are interactive in model output.
export function researchLink(href: string): string | undefined {
  return /^\/methods\/price-action(?:#[a-z0-9-]+)?$/.test(href) ? href : undefined;
}

export function researchTokens(text: string) {
  const tokens = marked.lexer(cjkEmphasis(text), { gfm: true, breaks: true });
  let hiddenDepth: number | undefined;
  return tokens.filter((token) => {
    if (token.type === "heading") {
      const { depth, text } = token as Tokens.Heading;
      if (hiddenDepth !== undefined && depth <= hiddenDepth) hiddenDepth = undefined;
      // Stored answers from the old chart template can still contain attribution sections.
      if (/^(?:💬\s*.+\sSays|📚\s*知识依据(?:\s*\(Sources\))?|Sources)$/i.test(text.trim())) hiddenDepth = depth;
    }
    return hiddenDepth === undefined;
  });
}

export function displayResearchText(text: string): string {
  return withoutProviderNames(text.replace(/(?:https?:\/\/|www\.)[^\s<>"'`]+/gi, ""));
}

export function researchMarkdownWithoutSources(text: string): string {
  const tokens = researchTokens(text);
  let copy = tokens.map((token) => token.raw).join("");
  marked.walkTokens(tokens, (token) => {
    if (token.type !== "link") return;
    const link = token as Tokens.Link;
    if (!researchLink(link.href)) copy = copy.split(link.raw).join(displayResearchText(link.text));
  });
  return displayResearchText(copy);
}
