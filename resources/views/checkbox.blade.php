<input type="hidden" name="{{ $field }}" value="0">
<label class="checkbox"><input name="{{ $field }}" type="checkbox" value="1" @checked(old($field, $checked))> {{ $label }}</label>
