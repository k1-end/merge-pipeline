import { Form, Link } from '@inertiajs/react';
import { useId } from 'react';

export function Field({ label, as: Input = 'input', children, ...props }) {
    const id = useId();

    return <div className="admin-field">
        <label className="form-label" htmlFor={id}>{label}</label>
        <Input id={id} className={Input === 'select' ? 'form-select' : 'form-control'} {...props}>{children}</Input>
    </div>;
}

export function Checkbox({ label, name, checked }) {
    return <label className="form-check">
        <input className="form-check-input" name={name} type="checkbox" value="1" defaultChecked={Boolean(checked)} />
        <span className="form-check-label">{label}</span>
    </label>;
}

export function SettingsForm({ action, children, submit, backUrl, checkboxes = [], secrets = [] }) {
    return <Form action={action} method="post" className="admin-fields" autoComplete="off"
        transform={(data) => ({ ...data, ...Object.fromEntries(checkboxes.map((name) => [name, data[name] ?? '0'])) })}
        resetOnError={secrets} resetOnSuccess={secrets} options={{ preserveScroll: 'errors' }} disableWhileProcessing>
        {children}
        <div className="d-flex align-items-center gap-3">
            <button className="btn btn-primary" type="submit">{submit}</button>
            {backUrl && <Link href={backUrl}>Cancel</Link>}
        </div>
    </Form>;
}
