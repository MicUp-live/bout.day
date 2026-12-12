import { WALKTHROUGH_DIR, writeMergedHelpCenter } from './walkthrough.mjs';

// Playwright globalTeardown: runs once after every worker has saved its chapters.
export default function finalizeHelp() {
  writeMergedHelpCenter(WALKTHROUGH_DIR);
}
