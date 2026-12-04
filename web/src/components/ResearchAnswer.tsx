import { createElement, Fragment, useMemo, type ReactNode } from 'react';
import type { Token, Tokens } from 'marked';
import { displayResearchText, researchLink, researchTokens } from '../lib/researchMarkdown';
import AnalysisChart from './AnalysisChart';
import { OptionsToolButton } from './OptionsToolButton';
import { parseAnalysisChart } from '../lib/analysisChart';
import { ui } from '../i18n';
// After the chart and options-button styles, the order these rules had at the end of research.css.
import '../styles/research-answer.css';

function inline(tokens: Token[] = []): ReactNode[] {
  return tokens.map((token, index) => {
    const nested = 'tokens' in token ? token.tokens : undefined;
    const children = inline(nested);
    switch (token.type) {
      case 'strong':
        return <strong key={index}>{children}</strong>;
      case 'em':
        return <em key={index}>{children}</em>;
      case 'del':
        return <del key={index}>{children}</del>;
      case 'codespan':
        return <code key={index}>{displayResearchText((token as Tokens.Codespan).text)}</code>;
      case 'br':
        return <br key={index} />;
      case 'link': {
        const link = token as Tokens.Link;
        const href = researchLink(link.href);
        if (/^(?:https?:\/\/|www\.)/i.test(link.text)) return null;
        return href ? <a key={index} href={href}>{children}</a> : <Fragment key={index}>{children}</Fragment>;
      }
      default:
        return (
          <Fragment key={index}>
            {nested ? children : 'text' in token ? displayResearchText(String(token.text)) : displayResearchText(token.raw)}
          </Fragment>
        );
    }
  });
}

function blocks(tokens: Token[]): ReactNode[] {
  return tokens.map((token, index) => {
    switch (token.type) {
      case 'space':
      case 'def':
        return null;
      case 'heading': {
        const heading = token as Tokens.Heading;
        return createElement(
          `h${Math.min(heading.depth + 2, 6)}`,
          { key: index },
          inline(heading.tokens),
        );
      }
      case 'paragraph':
        return <p key={index}>{inline(token.tokens)}</p>;
      case 'text':
        return (
          <Fragment key={index}>
            {'tokens' in token && token.tokens ? inline(token.tokens) : displayResearchText(String(token.text))}
          </Fragment>
        );
      case 'code':
        return (
          <pre key={index}>
            <code>{displayResearchText((token as Tokens.Code).text)}</code>
          </pre>
        );
      case 'hr':
        return <hr key={index} />;
      case 'blockquote':
        return <blockquote key={index}>{blocks((token as Tokens.Blockquote).tokens)}</blockquote>;
      case 'list': {
        const list = token as Tokens.List;
        const items = list.items.map((item, itemIndex) => (
          <li key={itemIndex}>{blocks(item.tokens)}</li>
        ));
        return list.ordered ? (
          <ol key={index} start={Number(list.start) || 1}>
            {items}
          </ol>
        ) : (
          <ul key={index}>{items}</ul>
        );
      }
      case 'table': {
        const table = token as Tokens.Table;
        return (
          <div
            key={index}
            className="rw-answer-table"
            role="region"
            aria-label={ui("研究数据表", "Research data table")}
            tabIndex={0}
          >
            <table>
              <thead>
                <tr>
                  {table.header.map((cell, cellIndex) => (
                    <th key={cellIndex}>{inline(cell.tokens)}</th>
                  ))}
                </tr>
              </thead>
              <tbody>
                {table.rows.map((row, rowIndex) => (
                  <tr key={rowIndex}>
                    {row.map((cell, cellIndex) => (
                      <td key={cellIndex}>{inline(cell.tokens)}</td>
                    ))}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        );
      }
      default:
        return <p key={index}>{'text' in token ? displayResearchText(String(token.text)) : displayResearchText(token.raw)}</p>;
    }
  });
}

// Render model output as React nodes so HTML and embedded content stay inert.
export default function ResearchAnswer({ text, chart, complete = true }: { text: string; chart?: unknown; complete?: boolean }) {
  const content = useMemo(() => {
    const tokens = researchTokens(text);
    const headings = tokens.filter((token): token is Tokens.Heading => token.type === 'heading');
    if (headings.length < 2) return blocks(tokens);
    const depth = Math.min(...headings.map(heading => heading.depth));
    const preamble: Token[] = [];
    const sections: { title: string; tokens: Token[] }[] = [];
    for (const token of tokens) {
      if (token.type === 'heading' && (token as Tokens.Heading).depth === depth) {
        sections.push({ title: (token as Tokens.Heading).text, tokens: [token] });
      } else if (sections.length) sections[sections.length - 1].tokens.push(token);
      else preamble.push(token);
    }
    const priority = (title: string) => /^(当前结论|结论|判断|核心判断|Summary|Conclusion|Assessment)$/i.test(title) ? 0
      : /关键(价位|位置)|Key levels/i.test(title) ? 1
      : /确认|失效|下一步|Confirmation|Invalidation|Next steps/i.test(title) ? 2 : 3;
    const primary = sections.filter(section => priority(section.title) < 3).sort((a,b) => priority(a.title) - priority(b.title));
    if (!primary.length) return blocks(tokens);
    const evidence = sections.filter(section => priority(section.title) === 3);
    return <>{blocks(preamble)}<div className="rw-answer-sections">{primary.map((section,index) => <section key={index}>{blocks(section.tokens)}</section>)}</div>
      {evidence.length > 0 && <details className="rw-answer-evidence"><summary>{ui('详细依据', 'Evidence')}</summary>{evidence.map((section,index) => <section key={index}>{blocks(section.tokens)}</section>)}</details>}</>;
  }, [text, ui('zh','en')]);
  const priceChart = useMemo(() => parseAnalysisChart(chart), [chart]);
  return <div className="rw-markdown"><AnalysisChart chart={chart} text={text} />{content}
    {complete && priceChart?.symbol && <div className="rw-analysis-tools"><OptionsToolButton symbol={priceChart.symbol} spot={priceChart?.bars[priceChart.bars.length - 1]?.close} /></div>}
  </div>;
}
