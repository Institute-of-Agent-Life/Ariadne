# Synthetic P01 panel with product and month fixed effects.
panel <- read.csv(file("stdin"), stringsAsFactors = FALSE)
panel <- subset(panel, product != "P40")
model <- lm(sales ~ factor(product) + factor(month) + ad:post,
            data = panel, na.action = na.fail)
fit <- summary(model)
coefs <- fit$coefficients

cat(sprintf("N= %d R2= %.9f\n", nobs(model), fit$r.squared))
cat("term estimate se\n")
cat(sprintf("%s %.9f %.9f\n", rownames(coefs), coefs[, 1], coefs[, 2]), sep = "")
cat("END MODEL\n")

if (!dir.exists("out")) dir.create("out")
write.csv(panel[c("product", "month")], "out/sample.csv", row.names = FALSE)
