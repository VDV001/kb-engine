-- The adapter loads period sales and return reversals with allocated FIFO costs.
WITH segments AS (
    SELECT 'total' AS kind, '' AS name, sale.* FROM sale
    UNION ALL SELECT 'product', product, sale.* FROM sale WHERE product <> ''
    UNION ALL SELECT 'channel', channel, sale.* FROM sale
), grouped AS (
    SELECT kind, name, SUM(units) AS units,
           SUM(sold_units) AS soldUnits, SUM(returned_units) AS returnedUnits,
           SUM(gross_revenue) AS grossRevenue, SUM(returned_revenue) AS returnedRevenue,
           SUM(revenue) AS revenue,
           SUM(cost) AS cost, SUM(commission) AS commission,
           SUM(logistics) AS logistics, SUM(advertising) AS advertising, SUM(unallocated) AS unallocated,
           SUM(revenue - cost - commission - logistics - advertising - unallocated) AS profit,
           SUM(unknown_cost_units) AS unknownCostUnits
    FROM segments GROUP BY kind, name
)
SELECT * FROM grouped
UNION ALL SELECT 'total', '', 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0 WHERE NOT EXISTS (SELECT 1 FROM sale)
ORDER BY kind DESC, name;
