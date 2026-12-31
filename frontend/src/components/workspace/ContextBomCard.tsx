import type { WorkspaceCaseDetail } from '../../types/domain';
import { formatShortDate } from '../../utils/format';

export function ContextBomCard({ caseDetail }: { caseDetail: WorkspaceCaseDetail }) {
  const orderItem =
    caseDetail.order.items.find((it) => it.id === caseDetail.orderItemId) ??
    caseDetail.order.items[0];

  return (
    <section
      id="konteks"
      aria-labelledby="heading-context-bom"
      className="work-ledger-section"
    >
      <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border pb-3">
        <h2 id="heading-context-bom" className="text-sm font-bold text-ink">
          Order details &amp; bill of materials
        </h2>
        <span className="text-xs font-semibold tabular-nums text-ink-muted">
          {caseDetail.order.orderNumber} • {formatShortDate(caseDetail.order.orderDate)}
        </span>
      </div>

      <div className="mt-3.5 grid grid-cols-1 gap-3 text-xs">
        <div className="rounded-xl border border-border bg-surface p-3.5">
          <div className="font-semibold text-ink-muted">Business customer{caseDetail.order.serviceArea ? ' & service area' : ''}</div>
          <div className="mt-1 text-sm font-bold text-ink">
            {caseDetail.order.customerCompany}
          </div>
          {(caseDetail.order.contactName || caseDetail.order.contactEmail) && (
            <div className="mt-0.5 text-ink-muted">
              PIC: {caseDetail.order.contactName ?? 'Customer'}{caseDetail.order.contactEmail ? ` (${caseDetail.order.contactEmail})` : ''}
            </div>
          )}
          {caseDetail.order.shippingAddress && (
            <div className="mt-1 text-ink">{caseDetail.order.shippingAddress}</div>
          )}
          {caseDetail.order.serviceArea && (
            <div className="mt-1.5 inline-block rounded border border-border bg-surface px-2 py-0.5 font-semibold tabular-nums text-ink">
              Area: {caseDetail.order.serviceArea}
            </div>
          )}
        </div>

        <div className="rounded-xl border border-border bg-surface p-3.5">
          <div className="font-semibold text-ink-muted">Affected item &amp; part</div>
          <div className="mt-1 text-sm font-bold text-ink">
            {caseDetail.affectedProduct.productName}
          </div>
          <div className="text-ink-muted tabular-nums">
            SKU: {caseDetail.affectedProduct.sku}{caseDetail.affectedProduct.variant ? ` (${caseDetail.affectedProduct.variant})` : ''}
          </div>
          <div className="mt-2 flex flex-wrap items-center gap-2">
            <span className="rounded border border-border bg-surface px-2 py-0.5 font-semibold tabular-nums text-ink">
              Affected quantity: {caseDetail.affectedQuantity}
            </span>
            <span className="rounded border border-border bg-surface px-2 py-0.5 font-semibold text-ink">
              {caseDetail.component
                ? `${caseDetail.component.code} (${caseDetail.component.name})`
                : 'Part not specified. KITO can identify it from the bill of materials.'}
            </span>
          </div>
        </div>
      </div>

      <div className="mt-3 rounded-xl border border-border bg-surface/80 p-3.5">
        <div className="text-xs font-semibold text-ink-muted">Issue description</div>
        <p className="mt-1 text-sm leading-relaxed text-ink">{caseDetail.description}</p>
      </div>

      {orderItem && (
        <div className="mt-4">
          <h3 className="text-xs font-bold text-ink-muted">
            Compatible parts {orderItem.sku ? `(${orderItem.sku})` : ''}
          </h3>
          <ul className="mt-2 divide-y divide-border overflow-hidden rounded-xl border border-border">
            {orderItem.bomComponents.map((bom) => {
              const isAffected = caseDetail.component?.id === bom.id;
              const pathLabel =
                bom.replaceability === 'TECHNICIAN_REQUIRED'
                  ? 'Technician visit'
                  : 'Shippable part';
              return (
                <li
                  key={bom.id}
                  className={`px-3 py-2.5 text-xs ${
                    isAffected ? 'bg-approve/10' : 'bg-surface'
                  }`}
                >
                  <div className="flex flex-wrap items-center justify-between gap-1.5">
                    <div className="flex flex-wrap items-center gap-1.5 min-w-0">
                      <span className="font-mono text-[11px] font-semibold tabular-nums text-ink-muted">
                        {bom.code}
                      </span>
                      <span className={`text-ink ${isAffected ? 'font-bold' : 'font-semibold'}`}>
                        {bom.name}
                      </span>
                      {isAffected && (
                        <span className="inline-flex shrink-0 items-center rounded border border-approve bg-surface px-1.5 py-0.5 text-[10px] font-bold text-approve">
                          AFFECTED
                        </span>
                      )}
                    </div>
                  </div>
                  <div className="mt-1 flex flex-wrap items-center gap-x-3 gap-y-0.5 text-[11px] text-ink-muted tabular-nums">
                    <span>{pathLabel}</span>
                    <span>Qty/unit: <strong className="font-semibold text-ink">{bom.quantityPerUnit}</strong></span>
                    <span>
                      Stock:{' '}
                      <strong className="font-semibold text-ink">
                        {bom.warehouseStockTotal ?? 'Checked by KITO'}
                      </strong>
                    </span>
                  </div>
                </li>
              );
            })}
          </ul>
        </div>
      )}
    </section>
  );
}
