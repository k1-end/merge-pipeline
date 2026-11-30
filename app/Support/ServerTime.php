<?php

namespace App\Support;

use Carbon\CarbonImmutable;
use DateTimeInterface;
use DateTimeZone;

final class ServerTime
{
    public static function zone(): string
    {
        static $zone = null;
        if ($zone !== null) {
            return $zone;
        }
        $system = is_readable('/etc/timezone') ? trim((string) file_get_contents('/etc/timezone')) : '';
        $link = realpath('/etc/localtime') ?: '';
        $fromLink = str_contains($link, '/zoneinfo/') ? explode('/zoneinfo/', $link, 2)[1] : '';
        foreach ([config('pipeline.display_timezone'), $system, getenv('TZ'), $fromLink, 'UTC'] as $candidate) {
            if (is_string($candidate) && in_array($candidate, DateTimeZone::listIdentifiers(DateTimeZone::ALL_WITH_BC), true)) {
                return $zone = $candidate;
            }
        }

        return $zone = 'UTC';
    }

    public static function format(?DateTimeInterface $date): string
    {
        return $date ? CarbonImmutable::instance($date)->setTimezone(self::zone())->format('M j, Y H:i:s T') : '—';
    }
}
