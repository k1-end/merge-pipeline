<?php

namespace App\Models;

use Illuminate\Database\Eloquent\Model;

class SizeLabelPolicy extends Model
{
    protected $table = 'size_label_policy';

    protected $guarded = [];

    protected function casts(): array
    {
        return ['enabled' => 'boolean'];
    }

    public static function current(): self
    {
        return self::firstOrCreate(['id' => 1])->refresh();
    }

    public function classify(int $lines): string
    {
        return match (true) {
            $lines <= $this->xs_max => 'size/XS',
            $lines <= $this->s_max => 'size/S',
            $lines <= $this->m_max => 'size/M',
            $lines <= $this->l_max => 'size/L',
            default => 'size/XL',
        };
    }
}
