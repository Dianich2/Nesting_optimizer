import './collection-controls.css'

export function CollectionSearch({ value, onChange, label, disabled }: {
    value: string
    onChange: (value: string) => void
    label: string
    disabled?: boolean
}) {
    return (
        <label className="collection-search">
            <span>{label}</span>
            <input type="search" maxLength={200} value={value}
                placeholder="Название или ID" disabled={disabled}
                onChange={(event) => onChange(event.target.value)} />
        </label>
    )
}

export function CollectionPager({ label, page, size, total, hasNext, onPage, onSize, disabled }: {
    label: string
    page: number
    size: number
    total: number | null
    hasNext?: boolean
    onPage: (page: number) => void
    onSize?: (size: number) => void
    disabled?: boolean
}) {
    const pages = total === null ? null : Math.max(1, Math.ceil(total / size))
    return (
        <nav className="collection-pager" aria-label={label}>
            <button type="button" className="collection-button" disabled={disabled || page <= 1}
                onClick={() => onPage(page - 1)}>Назад</button>
            <span aria-label="Текущая страница">{pages === null ? `Страница ${page}` : `${page} / ${pages}`}</span>
            <button type="button" className="collection-button" disabled={disabled || (pages === null ? !hasNext : page >= pages)}
                onClick={() => onPage(page + 1)}>{pages === null ? 'Вперёд' : 'Далее'}</button>
            {total !== null && <span className="collection-range">
                {total ? `${(page - 1) * size + 1}–${Math.min(page * size, total)} из ${total}` : '0 элементов'}
            </span>}
            {onSize && (
                <label>На странице{' '}
                    <select value={size} disabled={disabled}
                        onChange={(event) => onSize(Number(event.target.value))}>
                        {[10, 20, 50, 100].map((value) => <option key={value} value={value}>{value}</option>)}
                    </select>
                </label>
            )}
        </nav>
    )
}
