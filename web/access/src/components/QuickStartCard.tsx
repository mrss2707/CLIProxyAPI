import { useState } from 'react';
import { Check, Copy, Terminal } from 'lucide-react';
import { useI18n } from '../i18n';

interface QuickStartCardProps {
  baseUrl: string;
}

type SnippetTab = 'curl' | 'openai' | 'claude' | 'codex';

export function QuickStartCard({ baseUrl }: QuickStartCardProps) {
  const { t } = useI18n();
  const [tab, setTab] = useState<SnippetTab>('curl');
  const [copied, setCopied] = useState(false);

  const cleanBase = baseUrl.replace(/\/+$/, '');

  const snippets: Record<SnippetTab, string> = {
    curl: `curl ${cleanBase}/v1/chat/completions \\
  -H "Authorization: Bearer sk-sm-YOUR_TOKEN" \\
  -H "Content-Type: application/json" \\
  -d '{
    "model": "gpt-4o",
    "messages": [{"role": "user", "content": "Hello!"}]
  }'`,
    openai: `import OpenAI from "openai";

const client = new OpenAI({
  baseURL: "${cleanBase}/v1",
  apiKey: "sk-sm-YOUR_TOKEN",
});

const res = await client.chat.completions.create({
  model: "gpt-4o",
  messages: [{ role: "user", content: "Hello!" }],
});`,
    claude: `export ANTHROPIC_BASE_URL="${cleanBase}"
export ANTHROPIC_AUTH_TOKEN="sk-sm-YOUR_TOKEN"
claude`,
    codex: `export OPENAI_BASE_URL="${cleanBase}/v1"
export OPENAI_API_KEY="sk-sm-YOUR_TOKEN"
codex`,
  };

  const handleCopy = async () => {
    await navigator.clipboard.writeText(snippets[tab]);
    setCopied(true);
    setTimeout(() => setCopied(false), 1800);
  };

  const tabs: { id: SnippetTab; label: string }[] = [
    { id: 'curl', label: 'cURL' },
    { id: 'openai', label: 'OpenAI SDK' },
    { id: 'claude', label: 'Claude Code' },
    { id: 'codex', label: 'Codex CLI' },
  ];

  return (
    <div className="rounded-2xl border border-slate-200 bg-white p-5 shadow-xs dark:border-slate-800 dark:bg-slate-900">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex items-center gap-2">
          <Terminal className="h-4 w-4 text-indigo-500" />
          <h2 className="text-sm font-semibold text-slate-900 dark:text-white">
            {t('quickStartTitle')}
          </h2>
        </div>
        <div className="text-xs text-slate-500 dark:text-slate-400">
          {t('baseUrlLabel')}:{' '}
          <code className="rounded bg-slate-100 px-1.5 py-0.5 font-mono text-slate-800 dark:bg-slate-800 dark:text-slate-200">
            {cleanBase}
          </code>
        </div>
      </div>

      <div className="mt-3 flex flex-wrap items-center justify-between gap-2 border-b border-slate-200 pb-2 dark:border-slate-800">
        <div className="flex flex-wrap gap-1">
          {tabs.map((item) => (
            <button
              key={item.id}
              type="button"
              onClick={() => setTab(item.id)}
              className={`rounded-lg px-3 py-1.5 text-xs font-medium transition-colors ${
                tab === item.id
                  ? 'bg-indigo-600 text-white'
                  : 'text-slate-600 hover:bg-slate-100 dark:text-slate-400 dark:hover:bg-slate-800'
              }`}
            >
              {item.label}
            </button>
          ))}
        </div>

        <button
          type="button"
          onClick={handleCopy}
          className="inline-flex items-center gap-1.5 rounded-lg border border-slate-200 px-2.5 py-1 text-xs font-medium text-slate-700 hover:bg-slate-50 dark:border-slate-700 dark:text-slate-300 dark:hover:bg-slate-800"
        >
          {copied ? <Check className="h-3.5 w-3.5 text-emerald-500" /> : <Copy className="h-3.5 w-3.5" />}
          {copied ? t('copied') : t('copy')}
        </button>
      </div>

      <pre className="mt-3 overflow-x-auto rounded-xl bg-slate-950 p-4 font-mono text-xs leading-relaxed text-slate-100">
        <code>{snippets[tab]}</code>
      </pre>
    </div>
  );
}
