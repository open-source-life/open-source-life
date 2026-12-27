import { execFileSync } from 'node:child_process';
import { mkdtempSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

export default function setup() {
	const dir = mkdtempSync(join(tmpdir(), 'osl-fixtures-'));
	const exe = join(dir, 'journal');
	execFileSync('go', ['build', '-o', exe, '../internal/journal/testdata/fixture.go']);
	process.env.OSL_TEST_JOURNAL = exe;
	return () => rmSync(dir, {recursive: true, force: true});
}
