import { lazy, Suspense } from 'react';
import type { Feed, Folder, SessionUser } from './api';
import { FeedModal } from './FeedModal';
import { FolderModal } from './FolderModal';
import type { FolderDeletion } from './hooks/useLibrary';
import { MarkAllReadDialog } from './MarkAllReadDialog';

// Rarely opened dialogs are split into their own chunks and loaded on first use.
// Adding a feed or folder and marking all as read stay in the main bundle.
const FolderManager = lazy(() => import('./FolderManager').then((module) => ({ default: module.FolderManager })));
const FolderDeleteDialog = lazy(() => import('./FolderManager').then((module) => ({ default: module.FolderDeleteDialog })));
const OpmlImportModal = lazy(() => import('./OpmlImportModal').then((module) => ({ default: module.OpmlImportModal })));
const ProfileModal = lazy(() => import('./ProfileModal').then((module) => ({ default: module.ProfileModal })));
const AppPasswordsModal = lazy(() => import('./AppPasswordsModal').then((module) => ({ default: module.AppPasswordsModal })));
const RulesModal = lazy(() => import('./RulesModal').then((module) => ({ default: module.RulesModal })));
const ShortcutsDialog = lazy(() => import('./ShortcutsDialog').then((module) => ({ default: module.ShortcutsDialog })));

/** The dialog the reader shows, with the data it edits. */
export type ReaderDialog =
  | { kind: 'feed' }
  | { kind: 'editFeed'; feed: Feed }
  | { kind: 'folder' }
  | { kind: 'editFolder'; folder: Folder }
  | { kind: 'manageFolders' }
  | { kind: 'deleteFolder'; folder: Folder }
  | { kind: 'profile' }
  | { kind: 'markAllRead' }
  | { kind: 'importOpml' }
  | { kind: 'rules' }
  | { kind: 'appPasswords' }
  | { kind: 'shortcuts' };

type Props = {
  dialog: ReaderDialog | null;
  onOpen: (dialog: ReaderDialog) => void;
  onClose: () => void;
  user: SessionUser;
  feeds: Feed[];
  folders: Folder[];
  viewTitle: string;
  onFeedSubscribed: (feed: Feed) => void;
  onFeedUpdated: (feed: Feed, urlChanged: boolean) => void;
  onFeedUnsubscribed: (feed: Feed) => void;
  onFolderCreated: (folder: Folder) => void;
  onFolderUpdated: (folder: Folder) => void;
  onFolderDeleted: (folder: Folder, deletion: FolderDeletion) => void;
  onUserUpdated: (user: SessionUser) => void;
  onMarkAllRead: () => Promise<unknown>;
  onImported: () => void;
};

export function ReaderDialogs(props: Props) {
  // A lazy dialog renders nothing while its chunk loads (usually a few ms).
  return <Suspense fallback={null}><ReaderDialog {...props} /></Suspense>;
}

function ReaderDialog({ dialog, onOpen, onClose, user, feeds, folders, viewTitle, ...handlers }: Props) {
  switch (dialog?.kind) {
    case 'feed':
    case 'editFeed': {
      const feed = dialog.kind === 'editFeed' ? dialog.feed : null;
      return <FeedModal key={feed ? `feed-${feed.id}` : 'feed'} feed={feed} folders={folders} onClose={onClose} onSubscribed={handlers.onFeedSubscribed} onUpdated={handlers.onFeedUpdated} onUnsubscribed={handlers.onFeedUnsubscribed} />;
    }
    case 'folder':
    case 'editFolder': {
      const folder = dialog.kind === 'editFolder' ? dialog.folder : null;
      return <FolderModal key={folder ? `folder-${folder.id}` : 'folder'} folder={folder} onClose={onClose} onCreated={handlers.onFolderCreated} onUpdated={handlers.onFolderUpdated} />;
    }
    case 'manageFolders':
      return <FolderManager folders={folders} feeds={feeds} onRename={(folder) => onOpen({ kind: 'editFolder', folder })} onDelete={(folder) => onOpen({ kind: 'deleteFolder', folder })} onClose={onClose} />;
    case 'deleteFolder':
      return <FolderDeleteDialog folder={dialog.folder} folders={folders} feeds={feeds} onClose={onClose} onDeleted={handlers.onFolderDeleted} />;
    case 'profile':
      return <ProfileModal user={user} onClose={onClose} onUserUpdated={handlers.onUserUpdated} />;
    case 'markAllRead':
      return <MarkAllReadDialog viewTitle={viewTitle} onConfirm={handlers.onMarkAllRead} onClose={onClose} />;
    case 'importOpml':
      return <OpmlImportModal onClose={onClose} onImported={handlers.onImported} />;
    case 'appPasswords':
      return <AppPasswordsModal email={user.email} onClose={onClose} />;
    case 'rules':
      return <RulesModal feeds={feeds} onClose={onClose} />;
    case 'shortcuts':
      return <ShortcutsDialog onClose={onClose} />;
    default:
      return null;
  }
}
