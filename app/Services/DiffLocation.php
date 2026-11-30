<?php

namespace App\Services;

final class DiffLocation
{
    public static function resolve(array $changes, string $file, ?int $line, string $side): ?array
    {
        $side = $side === 'old' ? 'old' : 'new';
        $same = $sameNew = $any = $anyNew = null;
        foreach (self::locations($changes) as $position) {
            $any ??= $position;
            if ($position['new_line'] !== null) {
                $anyNew ??= $position;
            }
            if ($file === $position['old_path'] || $file === $position['new_path']) {
                if ($line !== null && $position[$side.'_line'] === $line) {
                    return [...$position, 'side' => $side, 'fallback' => false];
                }
                $same ??= $position;
                if ($position['new_line'] !== null) {
                    $sameNew ??= $position;
                }
            }
        }
        $fallback = $sameNew ?? $same ?? $anyNew ?? $any;

        return $fallback ? [...$fallback, 'side' => $fallback['new_line'] !== null ? 'new' : 'old', 'fallback' => true] : null;
    }

    private static function locations(array $changes): iterable
    {
        foreach ($changes as $change) {
            $hunk = [];
            $old = $new = $oldLeft = $newLeft = 0;
            foreach (explode("\n", $change['diff']) as $text) {
                if (preg_match('/^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@/', $text, $m, PREG_UNMATCHED_AS_NULL)) {
                    if (! $oldLeft && ! $newLeft) {
                        yield from $hunk;
                    }
                    $hunk = [];
                    [$old, $oldLeft, $new, $newLeft] = [(int) $m[1], (int) ($m[2] ?? 1), (int) $m[3], (int) ($m[4] ?? 1)];

                    continue;
                }
                if ((! $oldLeft && ! $newLeft) || $text === '' || ! str_contains(' +-', $text[0])) {
                    continue;
                }
                $usesOld = $text[0] !== '+';
                $usesNew = $text[0] !== '-';
                if (($usesOld && ! $oldLeft) || ($usesNew && ! $newLeft)) {
                    $hunk = [];
                    $oldLeft = $newLeft = 0;

                    continue;
                }
                $hunk[] = ['old_path' => ($change['old_path'] ?? '') ?: $change['file_path'], 'new_path' => $change['file_path'], 'old_line' => $usesOld ? $old++ : null, 'new_line' => $usesNew ? $new++ : null];
                $oldLeft -= (int) $usesOld;
                $newLeft -= (int) $usesNew;
            }
            if (! $oldLeft && ! $newLeft) {
                yield from $hunk;
            }
        }
    }
}
