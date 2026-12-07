import { Link } from 'react-router';
import { useId } from 'react';
import { Notice, useMutation } from './AdminUi';

export function Field({ label, as: Input = 'input', children, ...props }) {
    const id = useId();
    return <div className="admin-field">
        <label className="form-label" htmlFor={id}>{label}</label>
        <Input id={id} className={Input === 'select' ? 'form-select' : 'form-control'} {...props}>{children}</Input>
    </div>;
}

export function Checkbox({ label, name, checked }) {
    return <label className="form-check">
        <input className="form-check-input" name={name} type="checkbox" defaultChecked={Boolean(checked)} />
        <span className="form-check-label">{label}</span>
    </label>;
}

export function SettingsForm({ action, method = 'POST', children, submit, backUrl, checkboxes = [], secrets = [], numbers = [] }) {
    const { send, pending, error, result } = useMutation();
    function save(event) {
        event.preventDefault();
        const form = event.currentTarget;
        const data = Object.fromEntries(new FormData(form));
        for (const name of checkboxes) data[name] = form.elements.namedItem(name).checked;
        for (const name of numbers) data[name] = Number(data[name]);
        for (const name of secrets) {
            if (!data[name]) delete data[name];
            form.elements.namedItem(name).value = '';
        }
        if (data.ai_provider_id === '') data.ai_provider_id = null;
        void send(action, { method, body: data, destination: backUrl });
    }
    return <form onSubmit={save} className="admin-fields" autoComplete="off">
        <fieldset className="admin-fields" disabled={pending}>
            {children}
            <Notice error={error} />
            {result && <p role="status" className="alert alert-success mb-0">Settings saved.</p>}
            <div className="d-flex align-items-center gap-3">
                <button className="btn btn-primary" type="submit">{submit}</button>
                {backUrl && <Link to={backUrl}>Cancel</Link>}
            </div>
        </fieldset>
    </form>;
}
