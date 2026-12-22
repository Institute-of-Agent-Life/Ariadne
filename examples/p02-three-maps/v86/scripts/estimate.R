# Synthetic product-month estimates. Join inputs by unit, never by row position.
panel <- read.csv("out/product_month.csv", stringsAsFactors = FALSE)
inputs <- read.csv("data/units.csv", stringsAsFactors = FALSE)
stopifnot(!anyDuplicated(inputs$unit), !anyDuplicated(panel$unit))
sampled <- panel[panel$in_sample == 1, c("unit", "x")]
idx <- match(sampled$unit, inputs$unit)
stopifnot(!anyNA(idx))
sampled[c("y", "a", "n")] <- inputs[idx, c("y", "a", "n")]

if ("--interaction" %in% commandArgs(trailingOnly = TRUE)) {
    sampled$nc <- sampled$n - mean(sampled$n)
    model <- lm(y ~ x + a + x:nc, data = sampled, na.action = na.fail)
} else {
    model <- lm(y ~ x + a, data = sampled, na.action = na.fail)
}
fit <- summary(model)
coefs <- fit$coefficients
write.csv(sampled["unit"], "out/sample.csv", row.names = FALSE, quote = FALSE)
cat(sprintf("N= %d R2= %.12f\n", nobs(model), fit$r.squared))
cat("term estimate se\n")
cat(sprintf("%s %.12f %.12f\n", rownames(coefs), coefs[, 1], coefs[, 2]), sep = "")
cat("END MODEL\n")
