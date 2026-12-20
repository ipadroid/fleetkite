import type { ButtonHTMLAttributes } from 'react';
import './ActionIcon.css';

const paths = {
  clock: 'M21 12a9 9 0 1 1-18 0 9 9 0 0 1 18 0M12 7v5l3 2',
  plus: 'M12 5v14M5 12h14', minus: 'M5 12h14', close: 'm6 6 12 12M18 6 6 18',
  refresh: 'M20 7v5h-5M4 17v-5h5M6 8a7 7 0 0 1 12-2l2 6M4 12l2 6a7 7 0 0 0 12-2',
  stop: 'M6 6h12v12H6z', split: 'M3 5h18v14H3zM12 5v14', splitVertical: 'M3 5h18v14H3zM3 12h18',
  maximizePane: 'M9 4H4v5m11-5h5v5M4 15v5h5m11-5v5h-5',
  restorePane: 'M4 9h5V4m11 5h-5V4M4 15h5v5m11-5h-5v5',
  link: 'M10 13a5 5 0 0 0 7.54.54l3-3a5 5 0 0 0-7.07-7.07l-1.72 1.71M14 11a5 5 0 0 0-7.54-.54l-3 3a5 5 0 0 0 7.07 7.07l1.71-1.71',
  unlink: 'M18.84 12.25l1.72-1.71a5 5 0 0 0-7.07-7.07l-1.72 1.71M5.16 11.75l-1.72 1.71a5 5 0 0 0 7.07 7.07l1.72-1.71M3 3l18 18',
  external: 'M13 4h7v7m0-7-9 9m-2-8H4v15h15v-5',
  hosts: 'M3 4h18v16H3zM9 4v16', folder: 'M3 6h7l2 2h9v11H3z',
  file: 'M6 3h8l4 4v14H6zM14 3v5h4', command: 'm12 3 9 5-9 5-9-5zM3 12l9 5 9-5M3 16l9 5 9-5',
  proxy: 'M5 7h14m-4-4 4 4-4 4M19 17H5m4-4-4 4 4 4',
  appearance: 'M4 6h16M4 12h16M4 18h16M8 4v4m8 2v4m-7 2v4',
  up: 'M12 20V4m-6 6 6-6 6 6', upload: 'M12 16V4m-5 5 5-5 5 5M4 15v5h16v-5',
  download: 'M12 4v12m-5-5 5 5 5-5M4 16v4h16v-4',
  folderPlus: 'M3 6h7l2 2h9v11H3zM12 10v6m-3-3h6',
  eye: 'M2 12s4-6 10-6 10 6 10 6-4 6-10 6-10-6-10-6zM12 9a3 3 0 1 0 0 6 3 3 0 0 0 0-6z',
  edit: 'm4 16 12-12 4 4L8 20H4zm10-10 4 4', trash: 'M4 6h16M9 6V3h6v3M6 6l1 15h10l1-15M10 10v7m4-7v7',
  terminal: 'M3 5h18v14H3zM7 9l3 3-3 3m6 0h4', bolt: 'm13 2-8 12h6l-1 8 9-12h-6z',
  more: 'M5 12h.1m6.9 0h.1m6.9 0h.1', copy: 'M8 8h12v12H8zM16 4H4v12',
  key: 'M10 14a5 5 0 1 1 4-4l7 7v4h-4v-3h-3z', lock: 'M5 10h14v10H5zm3 0V7a4 4 0 0 1 8 0v3',
  play: 'm7 4 13 8-13 8z', pin: 'M8 3h8l-1 7 3 4H6l3-4zm4 11v7',
  search: 'M15 15l5 5m-3-9a6 6 0 1 1-12 0 6 6 0 0 1 12 0z',
  wizard: 'M9.937 15.5A2 2 0 0 0 8.5 14.063l-6.135-1.582a.5.5 0 0 1 0-.962L8.5 9.936A2 2 0 0 0 9.937 8.5l1.582-6.135a.5.5 0 0 1 .963 0L14.063 8.5A2 2 0 0 0 15.5 9.937l6.135 1.581a.5.5 0 0 1 0 .964L15.5 14.063a2 2 0 0 0-1.437 1.437l-1.582 6.135a.5.5 0 0 1-.963 0zM20 3v4M22 5h-4M4 17v2M5 18H3',
  chevronDown: 'm6 9 6 6 6-6',
  send: 'M22 2 11 13M22 2l-7 20-4-9-9-4z',
  check: 'M20 6 9 17l-5-5',
  playbook: 'M6 4h11a2 2 0 0 1 2 2v14l-5-3-5 3V6a2 2 0 0 0-2-2H6a2 2 0 0 0-2 2v12',
  record: 'M12 12m-6 0a6 6 0 1 0 12 0a6 6 0 1 0 -12 0M12 3a9 9 0 1 0 0 18a9 9 0 1 0 0-18z',
  exportFile: 'M6 3h8l4 4v14H6zM14 3v5h4M12 17v-6m-3 3 3-3 3 3',
  activity: 'M3 12h4l3-7 4 14 3-7h4',
  compass: 'M12 3a9 9 0 1 0 0 18 9 9 0 1 0 0-18zm3.5 5.5-2 5-5 2 2-5z',
  fileEdit: 'M14 3H6v18h12v-8M14 3l4 4h-4V3zm-2 11 6-6 2 2-6 6H12v-2z',
} as const;

export function Icon({ name }: { name: keyof typeof paths }) {
  return <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor"
    strokeWidth={name === 'more' ? 3 : 1.7} strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d={paths[name]} /></svg>;
}

export function IconButton({ icon, label, className = '', ...props }: ButtonHTMLAttributes<HTMLButtonElement> & {
  icon: keyof typeof paths; label: string;
}) {
  return <button type="button" className={`action-icon ${className}`} title={label} aria-label={label} {...props}><Icon name={icon} /></button>;
}
