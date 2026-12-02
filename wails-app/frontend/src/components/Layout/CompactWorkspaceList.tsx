interface CompactEntry {
  key: number | string;
  name: string;
  title?: string;
  selected: boolean;
  onSelect: () => void;
}

const segmenter = typeof Intl.Segmenter === 'function' ? new Intl.Segmenter() : undefined;

function shortName(name: string) {
  const characters = segmenter ? Array.from(segmenter.segment(name), entry => entry.segment) : Array.from(name);
  return characters.length <= 6 ? name : characters.slice(0, 5).join('') + '…';
}

export function CompactWorkspaceList({ label, entries, disabled }: {
  label: string;
  entries: CompactEntry[];
  disabled?: boolean;
}) {
  if (!entries.length) return null;

  return <div className="workspace-compact-list" role="group" aria-label={label}>
    {entries.map(entry => {
      const title = entry.title ?? entry.name;
      return <button key={entry.key} type="button" className="workspace-compact-item"
        title={title} aria-label={title} aria-pressed={entry.selected}
        disabled={disabled} onClick={entry.onSelect}>
        {shortName(entry.name)}
      </button>;
    })}
  </div>;
}
