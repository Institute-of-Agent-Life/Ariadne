# Synthetic T04. Base R only. Refit both fixed effects on each App resample.
args <- commandArgs(trailingOnly=TRUE)
d <- read.csv(file("stdin"), stringsAsFactors=FALSE)
form <- if ("lag_active" %in% names(d)) y ~ x + lag_active + factor(app) + factor(month) else
                                         y ~ x + factor(app) + factor(month)
model <- lm(form, data=d, na.action=na.fail)
X <- model.matrix(model)
n <- nrow(X)
df <- df.residual(model)
e <- residuals(model)
bread <- solve(crossprod(X))
scores <- as.vector(X %*% bread[, "x"]) * e
if (args[1] == "iid") {
    variance <- bread["x", "x"] * sum(e^2) / df
} else if (args[1] == "hc1") {
    variance <- sum(scores^2) * n / df
} else {
    sums <- rowsum(scores, d$app)
    g <- nrow(sums)
    variance <- sum(sums^2) * g / (g-1) * (n-1) / df
    df <- g-1
}
cat(sprintf("%.17g %.17g %d %.17g %s G/(G-1)*(N-1)/(N-K)\n",
            coef(model)["x"], sqrt(variance), df, qt(.975, df), as.character(getRversion())))
if (nzchar(args[2])) {
    indexes <- split(seq_len(n), d$app)
    for (draw in strsplit(args[2], ";", fixed=TRUE)[[1]]) {
        idx <- unlist(indexes[strsplit(draw, ",", fixed=TRUE)[[1]]], use.names=FALSE)
        cat(sprintf("%.17g\n", lm.fit(X[idx,,drop=FALSE], d$y[idx])$coefficients["x"]))
    }
}
